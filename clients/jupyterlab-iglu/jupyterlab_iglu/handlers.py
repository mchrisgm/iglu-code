"""The server extension: passes the agent's socket on to the sidebar, behind Jupyter's sign-in."""

import asyncio
import json

import tornado
from jupyter_server.base.handlers import APIHandler
from jupyter_server.utils import url_path_join

from . import agent


class IglooHandler(APIHandler):
    @tornado.web.authenticated
    async def get(self):
        try:
            info = await asyncio.to_thread(agent.igloo)
        except OSError:
            self.set_status(503)
            self.finish(json.dumps({"error": "unreachable", "message": "The igloo's agent cannot be reached."}))
            return
        if info is None:
            self.set_status(503)
            self.finish(json.dumps({"error": "not_ready", "message": "Iglu has not told this igloo about itself yet."}))
            return
        self.finish(json.dumps(info))


class KeepWorkingHandler(APIHandler):
    @tornado.web.authenticated
    async def post(self):
        try:
            await asyncio.to_thread(agent.keep_working)
        except OSError:
            self.set_status(503)
            self.finish(json.dumps({"error": "unreachable", "message": "The igloo's agent cannot be reached."}))
            return
        self.set_status(204)
        self.finish()


class DataTestHandler(APIHandler):
    @tornado.web.authenticated
    async def post(self):
        source = (self.get_json_body() or {}).get("source")
        try:
            result = await asyncio.to_thread(agent.data_test, str(source))
        except OSError:
            self.set_status(503)
            self.finish(json.dumps({"error": "unreachable", "message": "The connection could not be tested."}))
            return
        self.finish(json.dumps(result))


def setup_handlers(web_app):
    base = web_app.settings["base_url"]
    web_app.add_handlers(
        ".*$",
        [
            (url_path_join(base, "iglu", "igloo"), IglooHandler),
            (url_path_join(base, "iglu", "keep-working"), KeepWorkingHandler),
            (url_path_join(base, "iglu", "data-test"), DataTestHandler),
        ],
    )
