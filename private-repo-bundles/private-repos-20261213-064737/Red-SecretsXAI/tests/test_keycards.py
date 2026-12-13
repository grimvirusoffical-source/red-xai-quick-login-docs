import os, sys, tempfile, unittest, ctypes
ROOT=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); sys.path.insert(0, ROOT)
from redsecretsxai import keycards as K, _librsx

class KeyCards(unittest.TestCase):
    def test_split_render_restore(self):
        d = tempfile.mkdtemp(); km = os.path.join(d, "k.kxai")
        L = K._L(); err = ctypes.c_int()
        s = L.rsx_session_open(b"pw", 2, km.encode(), ctypes.byref(err)); self.assertTrue(s); L.rsx_session_close(s)
        cards = K.split_port_key(b"pw", km, 2, 3, os.path.join(d, "cards"))
        self.assertEqual(len(cards), 3)
        for c in cards:
            self.assertTrue(open(c, "rb").read(8).startswith(b"\x89PNG"))
            self.assertEqual(K.read_card(c)[:4], b"RSXS")
        os.unlink(km); os.unlink(km + ".gen")
        with self.assertRaises(_librsx.LibrsxError):
            K.restore_from_cards(cards[:1], b"new", km)
        K.restore_from_cards([cards[2], cards[0]], b"new", km)
        s = L.rsx_session_open(b"new", 3, km.encode(), ctypes.byref(err)); self.assertTrue(s); L.rsx_session_close(s)

if __name__ == "__main__":
    unittest.main()
