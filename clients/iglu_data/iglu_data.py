"""Connect to the data sources attached to this igloo (Iglu spec §8.6).

Credentials never sit in files you can read: each call asks the iglu-data
helper, which asks Iglu's data broker and keeps the answer in tmpfs until it
expires (on Windows it asks each time). The non-secret settings come from the
file PROFILE, which Iglu writes when sources are attached; data/README.md in
your home folder lists them.

    import iglu_data
    conn = iglu_data.connect("trades-uat")        # a DB-API connection
    url = iglu_data.url("trades-uat")             # a SQLAlchemy URL
    df = iglu_data.read("trades-uat", "select 1")  # a pandas DataFrame

Standard library only; the adapters use pyodbc, psycopg (or psycopg2),
PyMySQL, oracledb, SQLAlchemy, boto3, the Snowflake and Databricks connectors
when they are installed.
"""

import base64
import importlib
import json
import os
import re
import shlex
import ssl
import struct
import subprocess
import urllib.error
import urllib.request
from urllib.parse import quote

__all__ = ["credential", "settings", "url", "connect", "engine", "read", "test"]
DRIVES = "/mnt/drives"

HELPER = "/usr/local/bin/iglu-data"
PROFILE = "/etc/profile.d/iglu-data.sh"
# The igloo's trust store in one file, with the firm's CAs.
CAS = "/etc/ssl/certs/ca-certificates.crt"
if os.name == "nt":  # a Windows igloo (internal/agentapi/desktop.go); its drives have letters, which the agent tests
    HELPER = r"C:\Program Files\Iglu\iglu-data.exe"
    PROFILE = r"C:\ProgramData\Iglu\public\data\iglu-data.sh"
    CAS = r"C:\ProgramData\Iglu\public\ca.pem"
# pyodbc's pre-connect attribute for an Entra access token (Microsoft ODBC
# Driver for SQL Server: SQL_COPT_SS_ACCESS_TOKEN).
SQL_COPT_SS_ACCESS_TOKEN = 1256

_SLUG = re.compile(r"^[a-z0-9][a-z0-9-]{0,62}$")


class Error(Exception):
    """Iglu refused, or the source cannot be reached this way."""


def _name(source):
    if not isinstance(source, str) or not _SLUG.match(source):
        raise Error("%r is not a data source's name; see ~/data/README.md" % (source,))
    return source.upper().replace("-", "_")


def credential(source):
    """The source's credential variables, such as IGLU_DATA_<NAME>_PASSWORD."""
    _name(source)
    done = subprocess.run([HELPER, "get", source], capture_output=True, text=True, check=False)
    if done.returncode != 0:
        raise Error(done.stderr.strip().removeprefix("iglu-data: ") or "iglu-data failed")
    return json.loads(done.stdout)


def settings(source):
    """The source's non-secret settings: host, port, database, dsn, mode, auth, ..."""
    prefix = "IGLU_DATA_%s_" % _name(source)
    found = {}
    try:
        with open(PROFILE, encoding="utf-8") as f:
            for line in f:
                parts = shlex.split(line.strip(), comments=True)
                if len(parts) == 2 and parts[0] == "export" and "=" in parts[1]:
                    key, value = parts[1].split("=", 1)
                    if key.startswith(prefix):
                        found[key[len(prefix):].lower()] = value
    except FileNotFoundError:
        pass
    if not found:
        raise Error("%s is not attached to this igloo. Attach it from the igloo's page in Iglu." % source)
    return found


def _secret(source):
    n = "IGLU_DATA_%s_" % _name(source)
    c = credential(source)
    return c.get(n + "USER", ""), c.get(n + "PASSWORD", ""), c.get(n + "TOKEN", ""), c


def _kind(s):
    kind = s.get("type", "")
    if kind in ("mssql", "oracle", "odbc_generic") and s.get("dsn"):
        return "odbc"
    if kind in ("snowflake", "databricks", "azure_blob", "adls"):
        return "config"
    return kind


def url(source):
    """A SQLAlchemy URL for a database source authenticated by password.

    It names the source's own settings (its ODBC data source, service or TNS
    entry), so its TLS rules apply. engine is safer still: it never holds the
    password, and refuses a MySQL server that offers no TLS.
    """
    s = settings(source)
    user, password, token, _ = _secret(source)
    if token:
        raise Error("%s signs in with a token; use iglu_data.connect or iglu_data.engine." % source)
    auth = quote(user, safe="") + (":" + quote(password, safe="") if password else "")
    kind = s.get("type")
    if kind == "postgres":
        return "postgresql+psycopg://%s@/?service=%s" % (auth, source)
    if kind == "mysql":
        where = "%s:%s/%s" % (s.get("host", ""), s.get("port", ""), quote(s.get("database", ""), safe=""))
        return "mysql+pymysql://%s@%s?%s" % (auth, where, _MYSQL_URL_TLS[_tls_mode(s)])
    if kind == "mssql":
        return "mssql+pyodbc://%s@%s" % (auth, s["dsn"])
    if kind == "oracle":
        return "oracle+oracledb://%s@IGLU_%s" % (auth, _name(source))
    raise Error("%s is not a database SQLAlchemy reaches; use iglu_data.connect." % source)


# tls_mode as PyMySQL's options, each checked against a real server.
_MYSQL_URL_TLS = {
    "VERIFY_IDENTITY": "ssl_ca=%s&ssl_check_hostname=true" % quote(CAS),
    "VERIFY_CA": "ssl_verify_cert=1",
    "REQUIRED": "ssl_verify_cert=0",
}


def _tls_mode(s):
    mode = s.get("tls_mode", "")
    return mode if mode in _MYSQL_URL_TLS else "VERIFY_IDENTITY"


def _mysql(source, s, user, password, **extra):
    pymysql = _module("pymysql")
    mode, tls = _tls_mode(s), ssl.create_default_context()
    tls.verify_flags &= ~ssl.VERIFY_X509_STRICT  # Python 3.13 refuses CAs that OpenSSL and the other clients take
    tls.check_hostname = mode == "VERIFY_IDENTITY"
    if mode == "REQUIRED":
        tls.verify_mode = ssl.CERT_NONE
    conn = pymysql.connect(host=s.get("host"), port=int(s.get("port", "3306")), database=s.get("database"),
                           user=user, password=password, ssl=tls, **extra)
    if not isinstance(conn._sock, ssl.SSLSocket):  # older PyMySQL goes on without TLS when the server offers none
        conn.close()
        raise Error("%s offers no encrypted connection, so Iglu did not use it." % source)
    return conn


def _access_token(token):
    """An Entra access token as the ODBC driver takes it: UTF-16-LE, length first."""
    raw = token.encode("utf-16-le")
    return struct.pack("<I", len(raw)) + raw


def _module(*names):
    for name in names:
        try:
            return importlib.import_module(name)
        except ImportError:
            continue
    raise Error("Install %s to connect this way." % " or ".join(names))


def connect(source):
    """A connection, or a client for storage and APIs, signed in for you."""
    return _connect(source)


def _connect(source, **extra):
    s = settings(source)
    user, password, token, cred = _secret(source)
    kind = _kind(s)
    if kind == "odbc":
        pyodbc = _module("pyodbc")
        conn = "DSN=%s;" % s["dsn"]
        if token:
            return pyodbc.connect(conn, attrs_before={SQL_COPT_SS_ACCESS_TOKEN: _access_token(token)})
        return pyodbc.connect(conn + "UID=%s;PWD={%s};" % (user, password.replace("}", "}}")))
    if kind == "postgres":
        pg = _module("psycopg", "psycopg2")
        return pg.connect(service=source, user=user, password=password)
    if kind == "mysql":
        return _mysql(source, s, user, password, **extra)
    if kind == "oracle":
        return _module("oracledb").connect(user=user, password=password, dsn="IGLU_" + _name(source))
    if kind == "s3":
        boto3 = _module("boto3")
        return boto3.Session(profile_name=s.get("profile", "iglu-" + source)).client("s3")
    if kind == "config":
        with open(s["config"], encoding="utf-8") as f:
            conf = json.load(f)
        if conf.get("type") == "snowflake":
            sf = _module("snowflake.connector")
            extra = {"token": token, "authenticator": "oauth"} if token else {"password": password}
            return sf.connect(account=conf.get("account"), user=user, warehouse=conf.get("warehouse"),
                              database=conf.get("database"), schema=conf.get("schema"), **extra)
        if conf.get("type") == "databricks":
            dbsql = _module("databricks.sql")
            return dbsql.connect(server_hostname=conf.get("host"), http_path=conf.get("http_path"), access_token=token or password)
    raise Error("Use iglu_data.credential(%r) with your own client for this source: %s." % (source, ", ".join(sorted(cred))))


def engine(source, **kwargs):
    """A SQLAlchemy engine. Each connection it opens comes from connect, with the source's TLS rules and a fresh credential."""
    sqlalchemy = _module("sqlalchemy")
    kind, extra = settings(source).get("type"), {}
    if kind == "postgres":
        dialect = "postgresql+" + _module("psycopg", "psycopg2").__name__
    elif kind == "mysql":
        dialect, extra = "mysql+pymysql", {"client_flag": 2}  # CLIENT.FOUND_ROWS, which SQLAlchemy counts on
    elif kind in ("mssql", "oracle"):
        dialect = {"mssql": "mssql+pyodbc", "oracle": "oracle+oracledb"}[kind]
    else:
        raise Error("%s is not a database SQLAlchemy reaches; use iglu_data.connect." % source)
    return sqlalchemy.create_engine(dialect + "://", creator=lambda: _connect(source, **extra), **kwargs)


def read(source, query, **kwargs):
    """Run a query and return a pandas DataFrame."""
    pandas = _module("pandas")
    return pandas.read_sql(query, engine(source), **kwargs)


class _Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None  # following would send the credential to another host


def _request(url, method, headers):
    """The status an HTTP server answers; its refusals are answers too."""
    try:
        with urllib.request.build_opener(_Stay).open(urllib.request.Request(url, method=method, headers=headers), timeout=30) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code


def _check(source):
    """Try the source once; returns what was tried, or raises."""
    s = settings(source)
    kind = s.get("type", "")
    if kind in ("smb", "nfs"):
        path = os.path.join(DRIVES, source)
        if not os.path.ismount(path):
            raise Error("The drive is not mounted yet. Restart the igloo to mount it.")
        with os.scandir(path) as entries:
            next(entries, None)
        return "Directory listing of " + path
    if kind == "s3":
        connect(source).list_objects_v2(Bucket=s.get("bucket", ""), Prefix=s.get("prefix", ""), MaxKeys=1)
        return "Listing of the bucket"
    if kind in ("azure_blob", "adls"):
        user, password, token, _ = _secret(source)
        with open(s["config"], encoding="utf-8") as f:
            conf = json.load(f)
        base = conf.get("endpoint") or "https://%s.blob.core.windows.net" % conf.get("account", "")
        where = "%s/%s?restype=container&comp=list&maxresults=1" % (base.rstrip("/"), quote(conf.get("container", ""), safe=""))
        headers, secret = {"x-ms-version": "2021-08-06"}, token or password
        if s.get("auth") == "entra_token":
            headers["Authorization"] = "Bearer " + secret
        elif "sig=" in secret:
            where += "&" + secret.lstrip("?")
        elif s.get("auth") != "anonymous":
            raise Error("Iglu can test this source with a SAS token or your Microsoft sign-in only. Try it with your own client.")
        status = _request(where, "GET", headers)
        if status >= 300:
            raise Error("The storage account answered HTTP %d." % status)
        return "Listing of the container"
    if kind == "http_api":
        user, password, token, _ = _secret(source)
        headers = {}
        if token:
            name = s.get("header")
            headers[name or "Authorization"] = token if name else "Bearer " + token
        elif user:
            headers["Authorization"] = "Basic " + base64.b64encode(("%s:%s" % (user, password)).encode()).decode()
        status = _request(s.get("url", ""), "HEAD", headers)
        if status in (401, 403, 407) or status >= 500:
            raise Error("The API answered HTTP %d." % status)
        return "HEAD request (HTTP %d)" % status
    conn, query = connect(source), "SELECT 1 FROM DUAL" if kind == "oracle" else "SELECT 1"
    try:
        cursor = conn.cursor()
        cursor.execute(query)
        cursor.fetchone()
    finally:
        conn.close()
    return query


def test(source):
    """Test from the igloo: {"ok", "check", "detail"}, never holding a secret."""
    secrets = []
    try:
        if settings(source).get("type") not in ("smb", "nfs"):
            secrets = [v for k, v in credential(source).items() if not k.endswith(("_EXPIRES", "_USER")) and v]
        return {"ok": True, "check": _check(source), "detail": ""}
    except Exception as e:  # every driver raises its own
        said = str(e) or type(e).__name__
        for v in secrets:
            said = said.replace(v, "***")
        return {"ok": False, "check": "", "detail": said[:500]}
