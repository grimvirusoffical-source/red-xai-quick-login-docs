"""Red-SecretsXAI image layer (v2) - compatibility shim.

Implementation lives in redsecretsxai/_image.py (numpy + Pillow + zlib) with the
Reed-Solomon codec in redsecretsxai/rs.py. See docs/spec/.
"""
from redsecretsxai._image import *          # noqa: F401,F403
from redsecretsxai._image import (          # noqa: F401
    encode_image, decode_image, encode, decode, write_png_rgb, read_png_rgb,
    max_safe_noise, visual_key, header_seed, chacha20_keystream,
    DEFAULT_MODULE, DEFAULT_NOISE, DEFAULT_BITS, VERSION, MAX_NOISE, BORDER_PX,
)
