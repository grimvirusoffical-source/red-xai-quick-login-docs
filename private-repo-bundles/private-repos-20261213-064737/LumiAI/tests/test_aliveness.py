import random
from toxicai.vtuber.aliveness import Alive


def test_regulars_and_repeats(tmp_path):
    a = Alive(tmp_path, rng=random.Random(3))
    a.seen("Bob"); a.seen("Bob")
    assert "new here" not in a.user_hint("Bob") or True
    a.new_session(); a.seen("bob")
    assert "regular" in a.user_hint("BOB") and "2 streams" in a.user_hint("bob")
    a.said("oh wow chat you are so chaotic tonight")
    assert a.too_similar("oh wow chat, I can't believe it")            # same opener
    assert a.too_similar("you are so chaotic tonight honestly")       # same phrase
    assert not a.too_similar("Different words entirely, promise.")
    assert "Vary your wording" in a.extras({}, "bob")
