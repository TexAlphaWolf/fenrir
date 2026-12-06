"""Turn Discord message text into something pleasant to listen to."""

from __future__ import annotations

import re

_URL = re.compile(r"https?://\S+", re.IGNORECASE)
_CUSTOM_EMOJI = re.compile(r"<a?:(\w+):\d+>")
_USER_MENTION = re.compile(r"<@!?\d+>")
_ROLE_MENTION = re.compile(r"<@&\d+>")
_CHANNEL_MENTION = re.compile(r"<#\d+>")
_TIMESTAMP = re.compile(r"<t:\d+(?::[tTdDfFR])?>")
_MARKDOWN = re.compile(r"(\*\*|__|~~|\|\||`{1,3}|\*|_)")
_REPEATED = re.compile(r"(.)\1{4,}")  # "noooooooo" -> "nooo"
_SPACES = re.compile(r"\s+")


def clean_text(text: str) -> str:
    """Replace links, mentions and markdown with words a listener understands."""
    text = _URL.sub(" a link ", text)
    text = _CUSTOM_EMOJI.sub(lambda m: f" {m.group(1).replace('_', ' ')} ", text)
    text = _USER_MENTION.sub(" someone ", text)
    text = _ROLE_MENTION.sub(" a role ", text)
    text = _CHANNEL_MENTION.sub(" a channel ", text)
    text = _TIMESTAMP.sub(" a date ", text)
    text = _MARKDOWN.sub("", text)
    text = _REPEATED.sub(lambda m: m.group(1) * 3, text)
    return _SPACES.sub(" ", text).strip()
