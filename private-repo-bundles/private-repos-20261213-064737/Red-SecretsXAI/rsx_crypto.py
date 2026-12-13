"""Compatibility shim: the real module lives in redsecretsxai.rsx_crypto (ships in the wheel)."""
import sys as _sys
from redsecretsxai import rsx_crypto as _m
_sys.modules[__name__] = _m
