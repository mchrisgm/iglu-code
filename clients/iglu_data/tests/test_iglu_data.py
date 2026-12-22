import json
import os
import ssl
import stat
import struct
import sys
import tempfile
import types
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
import iglu_data  # noqa: E402

PROFILE = """# Written by Iglu
export IGLU_DATA_TRADES_UAT_TYPE='mssql'
export IGLU_DATA_TRADES_UAT_MODE='read'
export IGLU_DATA_TRADES_UAT_AUTH='service'
export IGLU_DATA_TRADES_UAT_HOST='trades-uat.firm.example'
export IGLU_DATA_TRADES_UAT_PORT='1433'
export IGLU_DATA_TRADES_UAT_DATABASE='Trades'
export IGLU_DATA_TRADES_UAT_DSN='IGLU_TRADES_UAT'
export IGLU_DATA_RISK_TYPE='mssql'
export IGLU_DATA_RISK_AUTH='entra_token'
export IGLU_DATA_RISK_DSN='IGLU_RISK'
export IGLU_DATA_REFDATA_TYPE='postgres'
export IGLU_DATA_REFDATA_HOST='refdata.firm.example'
export IGLU_DATA_REFDATA_PORT='5432'
export IGLU_DATA_REFDATA_DATABASE='reference'
export IGLU_DATA_LAKE_TYPE='s3'
export IGLU_DATA_LAKE_BUCKET='research'
export IGLU_DATA_LAKE_PROFILE='iglu-lake'
export IGLU_DATA_PRICES_TYPE='http_api'
export IGLU_DATA_PRICES_URL='https://prices.firm.example'
export IGLU_DATA_PRICES_HEADER='X-Api-Key'
export IGLU_DATA_SHARE_TYPE='smb'
export IGLU_DATA_CRM_TYPE='mysql'
export IGLU_DATA_CRM_HOST='crm.firm.example'
export IGLU_DATA_CRM_PORT='3306'
export IGLU_DATA_CRM_DATABASE='crm'
export IGLU_DATA_CRM_TLS_MODE='VERIFY_IDENTITY'
export IGLU_DATA_OLDCRM_TYPE='mysql'
export IGLU_DATA_OLDCRM_TLS_MODE='REQUIRED'
export IGLU_DATA_FEED_TYPE='odbc_generic'
export IGLU_DATA_FEED_DSN='IGLU_FEED'
"""

CREDENTIALS = {
    "trades-uat": {"IGLU_DATA_TRADES_UAT_USER": "svc@x", "IGLU_DATA_TRADES_UAT_PASSWORD": "p}w:/"},
    "risk": {"IGLU_DATA_RISK_TOKEN": "eyJ0"},
    "refdata": {"IGLU_DATA_REFDATA_USER": "svc_refdata", "IGLU_DATA_REFDATA_PASSWORD": "pw"},
    "lake": {"AWS_ACCESS_KEY_ID": "ASIA1"},
    "prices": {"IGLU_DATA_PRICES_TOKEN": "k3y"},
    "crm": {"IGLU_DATA_CRM_USER": "svc_crm", "IGLU_DATA_CRM_PASSWORD": "pw"},
    "oldcrm": {"IGLU_DATA_OLDCRM_USER": "svc_crm", "IGLU_DATA_OLDCRM_PASSWORD": "pw"},
    "feed": {"IGLU_DATA_FEED_USER": "u", "IGLU_DATA_FEED_PASSWORD": "pw"},
}


class IgluDataTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        iglu_data.PROFILE = os.path.join(self.dir, "iglu-data.sh")
        real = iglu_data._request, iglu_data.DRIVES
        self.addCleanup(lambda: (setattr(iglu_data, "_request", real[0]), setattr(iglu_data, "DRIVES", real[1])))
        with open(iglu_data.PROFILE, "w") as f:
            f.write(PROFILE)
        # A stand-in for the iglu-data helper: answers from CREDENTIALS.
        iglu_data.HELPER = os.path.join(self.dir, "iglu-data")
        with open(iglu_data.HELPER, "w") as f:
            f.write("#!%s\nimport json, sys\nc = %r\nif sys.argv[2] not in c:\n"
                    "    print('iglu-data: That data source is not attached to this igloo.', file=sys.stderr); sys.exit(1)\n"
                    "print(json.dumps(c[sys.argv[2]]))\n" % (sys.executable, CREDENTIALS))
        os.chmod(iglu_data.HELPER, stat.S_IRWXU)
        self.addCleanup(lambda: [sys.modules.pop(m, None) for m in ("pyodbc", "psycopg", "boto3", "pymysql", "sqlalchemy")])

    def fake(self, name, **attrs):
        m = types.ModuleType(name)
        for k, v in attrs.items():
            setattr(m, k, v)
        sys.modules[name] = m
        return m

    def test_settings_come_from_the_profile_and_credentials_from_the_helper(self):
        s = iglu_data.settings("trades-uat")
        self.assertEqual(s["host"], "trades-uat.firm.example")
        self.assertEqual(s["dsn"], "IGLU_TRADES_UAT")
        self.assertEqual(iglu_data.credential("refdata")["IGLU_DATA_REFDATA_USER"], "svc_refdata")

    def test_refusals_carry_iglus_message(self):
        with self.assertRaisesRegex(iglu_data.Error, "^That data source is not attached"):
            iglu_data.credential("warehouse")
        with self.assertRaisesRegex(iglu_data.Error, "not attached"):
            iglu_data.settings("warehouse")
        with self.assertRaisesRegex(iglu_data.Error, "not a data source"):
            iglu_data.credential("../etc")

    def test_url_escapes_the_credential_and_keeps_the_tls_settings(self):
        self.assertEqual(iglu_data.url("trades-uat"), "mssql+pyodbc://svc%40x:p%7Dw%3A%2F@IGLU_TRADES_UAT")
        self.assertEqual(iglu_data.url("refdata"), "postgresql+psycopg://svc_refdata:pw@/?service=refdata")
        self.assertEqual(iglu_data.url("crm"), "mysql+pymysql://svc_crm:pw@crm.firm.example:3306/crm"
                         "?ssl_ca=/etc/ssl/certs/ca-certificates.crt&ssl_check_hostname=true")
        self.assertTrue(iglu_data.url("oldcrm").endswith("?ssl_verify_cert=0"))
        with self.assertRaisesRegex(iglu_data.Error, "token"):
            iglu_data.url("risk")
        with self.assertRaisesRegex(iglu_data.Error, "not a database SQLAlchemy reaches"):
            iglu_data.url("feed")

    def mysql(self, encrypted):
        got = {}
        sock = ssl.SSLSocket.__new__(ssl.SSLSocket) if encrypted else object()
        self.fake("pymysql", connect=lambda **kw: got.update(kw) or types.SimpleNamespace(_sock=sock, close=lambda: got.update(closed=True)))
        return got

    def test_mysql_connects_with_the_sources_tls_mode_only(self):
        got = self.mysql(encrypted=True)
        iglu_data.connect("crm")
        self.assertEqual((got["ssl"].check_hostname, got["ssl"].verify_mode), (True, ssl.CERT_REQUIRED))
        iglu_data.connect("oldcrm")
        self.assertEqual((got["ssl"].check_hostname, got["ssl"].verify_mode), (False, ssl.CERT_NONE))
        got = self.mysql(encrypted=False)
        with self.assertRaisesRegex(iglu_data.Error, "no encrypted connection"):
            iglu_data.connect("oldcrm")
        self.assertTrue(got["closed"])

    def test_an_engine_opens_its_connections_through_connect(self):
        made = {}
        self.fake("sqlalchemy", create_engine=lambda url, creator, **kw: made.update(url=url, creator=creator, kw=kw))
        got = self.mysql(encrypted=True)
        iglu_data.engine("crm", echo=True)
        self.assertEqual((made["url"], made["kw"]), ("mysql+pymysql://", {"echo": True}))
        made["creator"]()
        self.assertEqual((got["client_flag"], got["ssl"].check_hostname), (2, True))
        self.fake("psycopg", connect=lambda **kw: kw)
        iglu_data.engine("refdata")
        self.assertEqual(made["url"], "postgresql+psycopg://")
        self.assertEqual(made["creator"]()["service"], "refdata")
        with self.assertRaisesRegex(iglu_data.Error, "not a database SQLAlchemy reaches"):
            iglu_data.engine("feed")

    def test_connect_uses_the_dsn_and_passes_entra_tokens_before_connecting(self):
        calls = []
        self.fake("pyodbc", connect=lambda conn, **kw: calls.append((conn, kw)) or "conn")
        self.assertEqual(iglu_data.connect("trades-uat"), "conn")
        self.assertEqual(calls[0], ("DSN=IGLU_TRADES_UAT;UID=svc@x;PWD={p}}w:/};", {}))
        iglu_data.connect("risk")
        conn, kw = calls[1]
        self.assertEqual(conn, "DSN=IGLU_RISK;")
        token = kw["attrs_before"][1256]
        self.assertEqual(struct.unpack("<I", token[:4])[0], len("eyJ0") * 2)
        self.assertEqual(token[4:].decode("utf-16-le"), "eyJ0")

    def test_connect_postgres_and_s3(self):
        got = {}
        self.fake("psycopg", connect=lambda **kw: got.update(kw) or "pg")
        self.assertEqual(iglu_data.connect("refdata"), "pg")
        self.assertEqual(got, {"service": "refdata", "user": "svc_refdata", "password": "pw"})

        class Session:
            def __init__(self, profile_name):
                got["profile"] = profile_name

            def client(self, name):
                return name

        self.fake("boto3", Session=Session)
        self.assertEqual(iglu_data.connect("lake"), "s3")
        self.assertEqual(got["profile"], "iglu-lake")

    def test_a_missing_adapter_says_what_to_install(self):
        sys.modules["pyodbc"] = None
        with self.assertRaisesRegex(iglu_data.Error, "Install pyodbc"):
            iglu_data.connect("trades-uat")

    def database(self, error=None):
        ran = []

        class Cursor:
            def execute(self, q):
                ran.append(q)

            def fetchone(self):
                return (1,)

        def connect(conn, **kw):
            if error:
                raise RuntimeError(error)
            return types.SimpleNamespace(cursor=Cursor, close=lambda: None)

        self.fake("pyodbc", connect=connect)
        return ran

    def test_from_the_igloo_runs_select_1(self):
        ran = self.database()
        self.assertEqual(iglu_data.test("trades-uat"), {"ok": True, "check": "SELECT 1", "detail": ""})
        self.assertEqual(ran, ["SELECT 1"])

    def test_from_the_igloo_never_repeats_a_secret(self):
        self.database("Login failed; PWD=p}w:/ is wrong")
        got = iglu_data.test("trades-uat")
        self.assertFalse(got["ok"])
        self.assertEqual(got["detail"], "Login failed; PWD=*** is wrong")

    def test_a_redirect_is_not_followed_with_the_credential(self):
        import http.server
        import threading

        seen = []

        class Moved(http.server.BaseHTTPRequestHandler):
            def do_HEAD(self):
                seen.append(self.path)
                self.send_response(302)
                self.send_header("Location", "/elsewhere")
                self.end_headers()

            def log_message(self, *args):
                pass

        server = http.server.HTTPServer(("127.0.0.1", 0), Moved)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        status = iglu_data._request("http://127.0.0.1:%d/api" % server.server_port, "HEAD", {"Authorization": "Bearer s"})
        self.assertEqual((status, seen), (302, ["/api"]))

    def test_from_the_igloo_sends_a_head_request(self):
        asked = []
        iglu_data._request = lambda url, method, headers: asked.append((url, method, headers)) or 405
        self.assertTrue(iglu_data.test("prices")["ok"])
        self.assertEqual(asked, [("https://prices.firm.example", "HEAD", {"X-Api-Key": "k3y"})])
        iglu_data._request = lambda url, method, headers: 401
        self.assertIn("401", iglu_data.test("prices")["detail"])

    def test_from_the_igloo_lists_a_mounted_drive_only(self):
        iglu_data.DRIVES = self.dir
        self.assertIn("not mounted", iglu_data.test("share")["detail"])


if __name__ == "__main__":
    unittest.main()
