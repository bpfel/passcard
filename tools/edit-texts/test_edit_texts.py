"""python3 tools/edit-texts/test_edit_texts.py"""
import json
import tempfile
import unittest
from pathlib import Path

from edit_texts import Texts, Corrections

FILES = {
    "profile.yaml": '''languages: [de, en]
cv_pdf: { en: cv-en.pdf, de: cv-de.pdf }
owner:
  headline: { en: "Head: of things", de: Leiterin }   # note
  bio:
    en: It's me, "Jane".
    de: Ich bin's, Jane.
  swapped: { de: 'Karl''s Karte', en: Card }
points:
  - en: "One"
    de: "Eins"
''',
    "extras/a/index.html": '<p><span lang="en">Card</span><span lang="de">Karte</span> <b lang="de">Allein</b></p>\n',
    "extras/a/content.js": '''const t = (en, de) => en;
export const CARDS = {
  "first-one": { title: t("Say \\"hi\\"", "Sag \\"hallo\\""), text: t(`At ${who}`, `Bei ${who}`) },
  second: { title: t("Card", "Karte"), again: t("Card", "Karte") },
};
''',
    "extras/a/texts.txt": "[intro]\ntitle.en = Card\ntitle.de = Karte\ntext.en = Long\n one\ntext.de = Lang\n und mehr\n[end]\ntitle.en = Bye\ntitle.de = Ende\n",
    "extras/a/x.min.js": 't("Not", "Nicht")',
    ".git/config.yaml": "a: { en: Not, de: Nicht }",
}
AWKWARD = 'Neu: „ü“ "x" \\ \'y\' #1, {z} `q`'


class Test(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name) / "content"
        for name, text in FILES.items():
            p = self.dir / name
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(text, "utf-8")

    def texts(self, lang="de", other="en"):
        return Texts(self.dir, lang, other)

    def test_finds_pairs(self):
        got = {(x["other"], x["text"]) for x in self.texts().items()}
        self.assertEqual(got, {
            ("Head: of things", "Leiterin"), ('It\'s me, "Jane".', "Ich bin's, Jane."), ("Card", "Karl's Karte"), ("One", "Eins"),
            ("Card", "Karte"), ('Say "hi"', 'Sag "hallo"'), ("At ${who}", "Bei ${who}"), ("Long one", "Lang und mehr"), ("Bye", "Ende")})

    def test_other_direction(self):
        a = {(x["other"], x["text"]) for x in self.texts().items()}
        b = {(x["text"], x["other"]) for x in self.texts("en", "de").items()}
        self.assertEqual(a, b)

    def test_nothing_changed_changes_nothing(self):
        t = self.texts()
        self.assertEqual(t.write({}), set())
        for name, text in FILES.items():
            self.assertEqual((self.dir / name).read_text("utf-8"), text)

    def test_awkward_text_survives(self):
        for lang, other in (("de", "en"), ("en", "de")):
            self.setUp()
            t = self.texts(lang, other)
            before = t.items()
            self.assertEqual(t.write({x["id"]: AWKWARD for x in before}), set())
            after = t.items()
            self.assertEqual({x["text"] for x in after}, {AWKWARD})
            self.assertEqual({x["other"] for x in after}, {x["other"] for x in before})

    def test_same_pair_is_changed_everywhere(self):
        t = self.texts()
        x = next(x for x in t.items() if x["file"].endswith("content.js") and x["text"] == "Karte")
        self.assertEqual(x["n"], 2)
        t.write({x["id"]: "Kärtchen"})
        self.assertEqual((self.dir / "extras/a/content.js").read_text("utf-8").count("Kärtchen"), 2)

    def test_changed_meanwhile_is_reported(self):
        t = self.texts()
        x = next(x for x in t.items() if x["text"] == "Leiterin")
        p = self.dir / "profile.yaml"
        p.write_text(p.read_text("utf-8").replace("Leiterin", "Chefin"), "utf-8")
        self.assertEqual(t.write({x["id"]: "Direktorin"}), {x["id"]})
        self.assertIn("Chefin", p.read_text("utf-8"))

    def test_corrections_file(self):
        c = Corrections(self.dir.parent / "c.json")
        self.assertEqual(c.load(), {})
        c.save({"id": "a", "new": "ü", "text": "u", "extra": "dropped"})
        self.assertEqual(json.loads(c.path.read_text("utf-8"))["a"]["new"], "ü")
        self.assertNotIn("extra", c.load()["a"])

    def test_engine_words(self):
        t = Texts(self.dir, "de", "en", engine=True)
        self.assertIn("Karte", {x["text"] for x in t.items() if x["file"].startswith("engine")})


if __name__ == "__main__":
    unittest.main()
