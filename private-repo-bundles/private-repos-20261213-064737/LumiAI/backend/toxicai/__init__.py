"""LumiAI — local multimodal creative studio (Toxic AI anime mode inside)."""
__version__ = "0.5.1"
__brand__ = "LumiAI"


def _private_sign_in_browser() -> None:
    """Any later ``webbrowser.open`` (including Lumi Connect) uses a private window."""
    import webbrowser

    def _open(url, new=0, autoraise=True):
        from .private_browser import PrivateBrowserError, open_login
        try:
            return bool(open_login(url).get("opened"))
        except PrivateBrowserError:
            return False

    webbrowser.open = _open
    webbrowser.open_new = _open
    webbrowser.open_new_tab = _open


_private_sign_in_browser()
