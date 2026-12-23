"""Written by iglu-agent (spec §12.15, §12.19); changes here are replaced."""
import json
import logging
from hashlib import sha256
from importlib.metadata import version
from urllib.parse import unquote

from jupyter_server.auth.identity import IdentityProvider, User
from tornado.web import HTTPError

log = logging.getLogger("iglu")


class Identity(IdentityProvider):
    """Names whoever Iglu's proxy says is there, so that people who share a
    notebook see each other by name (spec §12.19)."""

    def get_user(self, handler):
        username, _, name = handler.request.headers.get("X-Iglu-User", "").partition(" ")
        if not name:
            return super().get_user(handler)
        name = unquote(name)
        words = name.split()
        initials = (words[0][0] + words[-1][0] if len(words) > 1 else name[:1]).upper()
        return User(username=username, name=name, display_name=name, initials=initials)


def refuse_uploads(model, path, contents_manager, **kwargs):
    """Refuses what JupyterLab's uploader sends: every file, notebooks too, as
    type "file" in base64, which editors never save as.

    shortcut: a client calling the contents API itself can still send text, which pasting allows anyway."""
    if model.get("type") == "file" and model.get("format") == "base64":
        raise HTTPError(403, "Uploading files is not part of your access.")


# Iglu's proxy sends this header for a guest who may not run code. It comes back
# from a JupyterLab that keeps them to it, and without that they don't get in.
GUARD = "X-Iglu-Guard"


def is_trusted(cell):
    return (cell.get("metadata") or {}).get("trusted") not in (None, False)


def results(doc):
    """The results in a notebook, each with whether its cell is trusted."""
    found = set()
    for cell in doc.get("cells", type=Array):
        cell = cell.to_py()
        trusted = is_trusted(cell)
        for output in cell.get("outputs") or ():
            mark = sha256(json.dumps(output, sort_keys=True).encode()).digest()
            found |= {(mark, False), (mark, trusted)}
    return found


class Guard:
    """Tries out what a guest changes in a notebook before anybody else gets it.

    The result of a trusted cell may hold a script, which runs in the browser of
    everyone who has the notebook open: as the igloo's owner in the owner's. So
    a guest who may not run code may only move or remove results, and trusts none.

    shortcut: each such guest holds a copy of the notebook in memory, and what is
    not typing goes through all results; share the copy if notebooks get that big.
    """

    def __init__(self, doc):
        self.doc, self.copy, self.known, self.updates = doc, Doc(), set(), []
        self.changed, self.about = True, False
        cells, about = self.copy.get("cells", type=Array), self.copy.get("meta", type=Map)
        self.copy.apply_update(doc.get_update())
        self.watching = (  # each ends when nothing holds it any more
            cells.observe_deep(self.on_cells),
            about.observe_deep(self.on_about),
            self.copy.observe(lambda event: self.updates.append(event.update)),
        )
        self.following = doc.observe(lambda event: self.copy.apply_update(event.update))

    def on_cells(self, events):
        self.changed |= any(len(event.path) != 2 or event.path[1] != "source" for event in events)

    def on_about(self, events):
        self.about = True

    def allowed(self, update):
        """The parts of a guest's update that others may get now; none of a
        change that needs something else first. Raises for one that isn't allowed."""
        if self.changed:
            self.known |= results(self.doc)
        self.changed, self.about, self.updates = False, False, []
        self.copy.apply_update(update)
        if self.about or self.changed and not results(self.copy) <= self.known:
            raise PermissionError("a guest who may not run code changed a result")
        return self.updates

    def stop(self):
        self.doc.unobserve(self.following)


def guard_documents():
    """Has the shared documents of jupyter-collaboration guarded."""
    if not version("jupyter-server-ydoc").startswith("3.0."):
        raise ImportError("this version of jupyter-server-ydoc is not known to Iglu")
    prepare, on_message, on_close = Room.prepare, Room.on_message, Room.on_close
    update_cell = YNotebook._update_cell

    async def prepared(self):
        self.iglu_guard = None
        if self.request.headers.get(GUARD):
            self.set_header(GUARD, "1")
        await prepare(self)

    async def message(self, data):
        if not self.request.headers.get(GUARD) or data[:1] != b"\0" or data[1:2] == b"\0":
            return await on_message(self, data)  # not a change (the y-websocket protocol)
        if self.iglu_guard == "refused":
            return
        try:
            self.iglu_guard = self.iglu_guard or Guard(self.room.ydoc)
            updates = self.iglu_guard.allowed(read_message(data[2:]))
        except Exception as error:
            log.warning("A guest's change to a shared document was refused: %s", error)
            closed(self)
            self.iglu_guard = "refused"
            why = "Only people who may run code can change results."  # with the rest at most 123 bytes
            self.close(1003, json.dumps({"reason": "iglu", "errorReason": why, "reloadable": True}))
            return
        for update in updates:
            await on_message(self, create_update_message(update))

    def closed(self):
        if isinstance(self.iglu_guard, Guard):
            self.iglu_guard.stop()
            self.iglu_guard = None

    def on_closed(self):
        closed(self)
        on_close(self)

    def update(self, old_cell, new_cell, old_ycell):
        """Puts a cell in anew when the file has changed and is no longer trusted.
        JupyterLab shows the new results of a cell that it has before it sees that."""
        if is_trusted(old_cell) and not is_trusted(new_cell):
            return False
        return update_cell(self, old_cell=old_cell, new_cell=new_cell, old_ycell=old_ycell)

    Room.prepare, Room.on_message, Room.on_close = prepared, message, on_closed
    YNotebook._update_cell = update


try:
    from jupyter_ydoc.ynotebook import YNotebook
    from jupyter_server_ydoc.handlers import YDocWebSocketHandler as Room
    from pycrdt import Array, Doc, Map, create_update_message, read_message

    guard_documents()
except (ImportError, AttributeError) as error:
    log.warning("Guests who may not run code cannot join shared documents: %s", error)
