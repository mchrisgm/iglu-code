"""Iglu inside JupyterLab (spec §12.20): the sidebar, the server extension and %iglu."""


def _jupyter_labextension_paths():
    return [{"src": "labextension", "dest": "jupyterlab-iglu"}]


def _jupyter_server_extension_points():
    return [{"module": "jupyterlab_iglu"}]


def _load_jupyter_server_extension(server_app):
    from .handlers import setup_handlers

    setup_handlers(server_app.web_app)


def load_ipython_extension(ipython):
    """%load_ext jupyterlab_iglu adds the %iglu magic."""
    from .magic import iglu

    ipython.register_magic_function(iglu, "line", "iglu")
