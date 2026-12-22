"""Connect to the data sources attached to this igloo (Iglu spec §8.6).

Credentials never sit in files you can read: each call asks the iglu-data
helper, which asks Iglu's data broker and keeps the answer in tmpfs until it
expires. The non-secret settings come from /etc/profile.d/iglu-data.sh, which
Iglu writes when sources are attached; ~/data/README.md lists them.

    import iglu_data
    conn = iglu_data.connect("trades-uat")        # a DB-API connection
    url = iglu_data.url("trades-uat")             # a SQLAlchemy URL
    df = iglu_data.read("trades-uat", "select 1")  # a pandas DataFrame

Standard library only; the adapters use pyodbc, psycopg (or psycopg2),
PyMySQL, SQLAlchemy, boto3, the Snowflake and Databricks connectors when
they are installed.
"""

import base64
import importlib
import json
import os
import re
import shlex
import struct
import subprocess
import urllib.error
import urllib.request
from urllib.parse import quote

__all__ = ["credential", "settings", "url", "connect", "engine", "read", "test"]
DRIVES = "/mnt/drives"

HELPER = "/usr/local/bin/iglu-data"
PROFILE = "/etc/profile.d/iglu-data.sh"
MSSQL_DRIVER = "ODBC Driver 18 for SQL Server"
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
    """A SQLAlchemy URL for a database source authenticated by password."""
    s = settings(source)
    user, password, token, _ = _secret(source)
    if token:
        raise Error("%s signs in with a token; use iglu_data.connect or iglu_data.engine." % source)
    auth = quote(user, safe="") + (":" + quote(password, safe="") if password else "")
    where = "%s:%s/%s" % (s.get("host", ""), s.get("port", ""), quote(s.get("database", ""), safe=""))
    kind = _kind(s)
    if kind == "postgres":
        return "postgresql+psycopg://%s@%s" % (auth, where)
    if kind == "mysql":
        return "mysql+pymysql://%s@%s" % (auth, where)
    if kind == "odbc":
        return "mssql+pyodbc://%s@%s?driver=%s" % (auth, where, quote(MSSQL_DRIVER))
    raise Error("%s is not a database SQLAlchemy reaches; use iglu_data.connect." % source)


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
        pymysql = _module("pymysql")
        return pymysql.connect(host=s.get("host"), port=int(s.get("port", "3306")), database=s.get("database"), user=user, password=password)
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
    """A SQLAlchemy engine; sources that sign in with a token get a fresh one per connection."""
    sqlalchemy = _module("sqlalchemy")
    s = settings(source)
    if _kind(s) == "odbc" and s.get("auth") == "entra_token":
        return sqlalchemy.create_engine("mssql+pyodbc://", creator=lambda: connect(source), **kwargs)
    return sqlalchemy.create_engine(url(source), **kwargs)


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
    if kind == "oracle":
        user, password, _, _ = _secret(source)
        conn, query = _module("oracledb").connect(user=user, password=password, dsn="IGLU_" + _name(source)), "SELECT 1 FROM DUAL"
    else:
        conn, query = connect(source), "SELECT 1"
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
