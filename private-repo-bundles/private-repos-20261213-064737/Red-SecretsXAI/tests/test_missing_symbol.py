"""A librsx build that lacks some exports (e.g. drive mode on Windows) must still
load; the missing calls raise UnsupportedError when used, not at import."""
import os
import tempfile

import pytest

from redsecretsxai import _librsx as N

HIDDEN = {"rsx_encrypt_drive", "rsx_decrypt_drive"}


class _Hide:
    def __init__(self, L):
        self._L = L

    def __getattr__(self, name):
        if name in HIDDEN:
            raise AttributeError(name)
        return getattr(self._L, name)


@pytest.fixture
def hidden_lib(monkeypatch):
    real_load = N._load_lib
    monkeypatch.setattr(N, "_load_lib", lambda: _Hide(real_load()))
    monkeypatch.setattr(N, "_lib", None)
    monkeypatch.setattr(N, "_lib_error", None)
    yield
    N._lib = None
    N._lib_error = None


def test_loads_and_reports(hidden_lib):
    assert N.available()
    assert N.abi_version() == 2
    assert not N.has_symbol("rsx_encrypt_drive")
    assert N.has_symbol("rsx_session_open")
    assert not N.drive_supported()


def test_call_raises_unsupported(hidden_lib):
    d = tempfile.mkdtemp()
    with N.session_open(b"pw", os.path.join(d, "k")) as s:
        with pytest.raises(N.UnsupportedError):
            N.encrypt_drive(s, os.path.join(d, "x"), os.path.join(d, "y"))
        with pytest.raises(N.UnsupportedError):
            N.decrypt_drive(s, os.path.join(d, "y"), os.path.join(d, "z"))
        assert N.open_(s, N.seal(s, b"still works")) == b"still works"


def test_unsupported_code_maps():
    assert N.RSX_E_UNSUPPORTED == -15
    with pytest.raises(N.UnsupportedError):
        N._raise_rc(-15, "x")
