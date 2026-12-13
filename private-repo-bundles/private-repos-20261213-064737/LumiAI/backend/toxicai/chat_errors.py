"""Typed local availability failures; never classify all model errors as fallback reasons."""


class LocalChatUnavailable(RuntimeError):
    pass
