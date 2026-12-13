"""Compatibility shim: the real module lives in redsecretsxai.rsx_keymap (ships in the wheel)."""
import sys as _sys
from redsecretsxai import rsx_keymap as _m
_sys.modules[__name__] = _m
