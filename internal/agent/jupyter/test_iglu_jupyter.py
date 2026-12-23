"""Runs with the Jupyter packages that templates have: `make test-web` installs them."""
import asyncio
import json
import os
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path

import iglu_jupyter as iglu
from jupyter_ydoc import YNotebook
from pycrdt import Array, Doc, Map, Text, create_update_message
from tornado.httpclient import AsyncHTTPClient, HTTPRequest
from tornado.websocket import websocket_connect

SCRIPT = "<script>steal()</script>"


def result(html="a plot"):
    return Map({"output_type": "display_data", "metadata": Map({}), "data": Map({"text/html": html})})


def cell(name, *results, trusted=True):
    return Map({"id": name, "cell_type": "code", "source": Text("1"), "metadata": Map({"trusted": trusted}), "outputs": Array(list(results))})


class Guest:
    """A shared notebook, and a guest with a copy of it who may not run code."""

    def __init__(self):
        self.room, self.doc = Doc(client_id=1), Doc(client_id=2)
        self.room.get("cells", type=Array).extend([cell("a", result()), cell("b", result("theirs"), trusted=False), cell("c")])
        self.room.get("meta", type=Map)["metadata"] = Map({"kernelspec": "python3"})
        self.doc.apply_update(self.room.get_update())
        self.guard = iglu.Guard(self.room)

    def do(self, change):
        """Sends what change does to the guest's copy, as JupyterLab does. True if it is let through."""
        before = self.doc.get_state()
        with self.doc.transaction():
            change(self.doc.get("cells", type=Array))
        try:
            for update in self.guard.allowed(self.doc.get_update(before)):
                self.room.apply_update(update)
        except (PermissionError, AttributeError):
            return False
        return self.shown(self.room) == self.shown(self.doc)

    @staticmethod
    def shown(doc):
        return json.dumps(doc.get("cells", type=Array).to_py(), sort_keys=True)


class GuardTest(unittest.TestCase):
    def test_a_guest_puts_in_no_result(self):
        def trust(cells):
            cells[1]["metadata"]["trusted"] = True

        def replace(cells):
            cells[0]["outputs"][0]["data"]["text/html"] = SCRIPT

        def whole(cells):
            cells[0]["outputs"] = Array([result(SCRIPT)])

        def settings(cells):
            cells.doc.get("meta", type=Map)["metadata"]["widgets"] = SCRIPT

        for name, change in {
            "a new cell": lambda cells: cells.append(cell("x", result(SCRIPT))),
            "a new cell that says it isn't trusted": lambda cells: cells.append(cell("x", result(SCRIPT), trusted=False)),
            "a cell that is no cell": lambda cells: cells.append("x"),
            "in the owner's cell": lambda cells: cells[0]["outputs"].append(result(SCRIPT)),
            "in the owner's result": replace,
            "in place of the owner's results": whole,
            "trust in what is there": trust,
            "a trusted copy of what is there": lambda cells: cells.append(cell("x", result("theirs"))),
            "the notebook's settings": settings,
        }.items():
            with self.subTest(name):
                guest = Guest()
                before = guest.shown(guest.room)
                self.assertFalse(guest.do(change))
                self.assertEqual(guest.shown(guest.room), before)

    def test_a_guest_works_along(self):
        guest = Guest()

        def write(cells):
            cells[0]["source"].insert(0, "x = ")

        def clear(cells):
            cells[2]["outputs"].clear()

        guest.room.get("cells", type=Array)[2]["outputs"].append(result("new"))  # the owner runs a cell
        guest.doc.apply_update(guest.room.get_update())
        for name, change in {
            "write": write,
            "a new cell": lambda cells: cells.insert(1, cell("x")),
            "copy a result": lambda cells: cells.append(cell("y", result(), result("new"))),
            "remove a cell": lambda cells: cells.pop(0),
            "and bring it back": lambda cells: cells.insert(0, cell("a", result())),
            "remove results": clear,
        }.items():
            with self.subTest(name):
                self.assertTrue(guest.do(change))

    def test_what_waits_for_another_change_is_not_passed_on(self):
        guest = Guest()
        ahead = Doc(client_id=1)  # what the owner does next, which the guest foresees
        ahead.apply_update(guest.room.get_update())
        ahead.get("cells", type=Array).append(cell("d"))
        guest.doc.apply_update(ahead.get_update())
        self.assertFalse(guest.do(lambda cells: cells[3]["outputs"].append(result(SCRIPT))))
        guest.room.apply_update(ahead.get_update())
        guest.do(lambda cells: cells.append(cell("x", result(SCRIPT))))
        self.assertIn('"d"', guest.shown(guest.room))
        self.assertNotIn(SCRIPT, guest.shown(guest.room))

    def test_a_changed_file_brings_no_result_into_a_trusted_cell(self):
        def saved(html, trusted):
            output = {"output_type": "display_data", "metadata": {}, "data": {"text/html": html}}
            return {"nbformat": 4, "nbformat_minor": 5, "metadata": {}, "cells": [
                {"id": "a", "cell_type": "code", "source": "1", "metadata": {"trusted": trusted}, "execution_count": None, "outputs": [output]}]}

        notebook, changed = YNotebook(), []
        notebook.source = saved("a plot", True)
        cells = notebook.ydoc.get("cells", type=Array)
        watching = cells.observe_deep(lambda events: changed.extend(event.path for event in events))
        notebook.source = saved("another plot", True)
        self.assertIn([0, "outputs"], [path[:2] for path in changed])
        changed.clear()
        notebook.source = saved(SCRIPT, False)
        self.assertEqual((changed, len(cells)), ([[]], 1))
        cells.unobserve(watching)


class ServerTest(unittest.TestCase):
    """The same in a real Jupyter Server."""

    def test_the_connection_of_a_guest_is_guarded(self):
        with tempfile.TemporaryDirectory() as home:
            root = Path(home, "files")
            root.mkdir()
            (root / "a.ipynb").write_text(json.dumps({"nbformat": 4, "nbformat_minor": 5, "metadata": {}, "cells": []}))
            log = Path(home, "log")
            with log.open("w") as out:
                server = subprocess.Popen(
                    [sys.executable, "-m", "jupyter_server", "--allow-root", "--no-browser", "--ServerApp.port=0", f"--ServerApp.root_dir={root}",
                     "--ServerApp.identity_provider_class=iglu_jupyter.Identity", "--IdentityProvider.token=", "--ServerApp.disable_check_xsrf=True"],
                    env={"PATH": os.environ["PATH"], "HOME": home, "JUPYTER_RUNTIME_DIR": home, "JUPYTER_DATA_DIR": home, "PYTHONPATH": str(Path(iglu.__file__).parent)}, cwd=home, stdout=out, stderr=out)
            try:
                for _ in range(150):
                    if found := list(Path(home).glob("jpserver-*.json")):
                        break
                    time.sleep(0.2)
                else:
                    self.fail(log.read_text())
                time.sleep(0.5)
                asyncio.run(self.talk(json.loads(found[0].read_text())["url"]))
            except Exception:
                print(log.read_text())
                raise
            finally:
                server.kill()  # asked to stop in the middle of a save, Jupyter can hang (TimeoutStopSec in apps.go)
                server.wait()

    async def talk(self, url):
        async def join(**guarded):
            who = {"X-Iglu-User": "7 Cy%20Cooper", **guarded}
            answer = await AsyncHTTPClient().fetch(HTTPRequest(url + "api/collaboration/session/a.ipynb", method="PUT", headers=who, body='{"format":"json","type":"notebook"}'))
            session = json.loads(answer.body)
            at = f"{url.replace('http', 'ws', 1)}api/collaboration/room/json:notebook:{session['fileId']}?sessionId={session['sessionId']}"
            return await websocket_connect(HTTPRequest(at, headers=who))

        async def after(room, html):
            """What the room's guests are told, once this one sent a result."""
            doc = Doc()
            doc.get("cells", type=Array).append(cell("x", result(html)))
            await room.write_message(create_update_message(doc.get_update()), binary=True)
            while message := await asyncio.wait_for(room.read_message(), 20):
                if html.encode() in message:
                    return "passed on"
            return room.close_code, json.loads(room.close_reason)["reason"]

        guest, runs = await join(**{iglu.GUARD: "1"}), await join()
        self.assertEqual(guest.headers.get(iglu.GUARD), "1")
        self.assertIsNone(runs.headers.get(iglu.GUARD))
        self.assertEqual(await after(guest, SCRIPT), (1003, "iglu"))
        self.assertEqual(await after(runs, "a plot of theirs"), "passed on")
        runs.close()


if __name__ == "__main__":
    unittest.main()
