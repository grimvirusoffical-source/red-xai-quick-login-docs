#!/usr/bin/env python3
"""Red-SecretsXAI CLI (source-tree entry). The implementation ships in the wheel as
redsecretsxai/cli.py: run `redsecretsxai ...` or `python -m redsecretsxai ...`."""
import os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from redsecretsxai.cli import *  # noqa: F401,F403
from redsecretsxai.cli import main

if __name__ == "__main__":
    sys.exit(main())
