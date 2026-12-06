from app.text import clean_text


def test_links_and_mentions_become_words():
    text = "hey <@123456789> look https://example.com/x?y=1 in <#42> <@&7>"
    assert clean_text(text) == "hey someone look a link in a channel a role"


def test_custom_emoji_keeps_its_name():
    assert clean_text("nice <:wolf_howl:123> <a:party:456>") == "nice wolf howl party"


def test_markdown_and_repeats_are_removed():
    assert clean_text("**so** ~~bad~~ ||secret|| noooooooo") == "so bad secret nooo"


def test_only_noise_becomes_empty():
    assert clean_text("   ** __ ") == ""
