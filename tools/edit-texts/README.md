# Text editor

Proofread every text of your card in one place, next to its other language. It
runs on your own computer, needs only Python 3.9 or newer, and changes no file until
you say so.

```sh
python3 tools/edit-texts/edit_texts.py path/to/content            # open http://localhost:8086
python3 tools/edit-texts/edit_texts.py path/to/content --show     # list corrections and notes
python3 tools/edit-texts/edit_texts.py path/to/content --write    # put them into the files
```

- What you type is saved at once in `corrections.json` beside the content directory.
  Keep that file out of Git. `--write` renames it with the date.
- **Unread** shows what is left. Ctrl+Enter marks a text as read and goes to the next.
- **Note** is for anything the text alone can't say, such as "change the English too".
- `--lang en --other de` edits English beside German.
- `--engine` adds passcard's own buttons, messages and emails (`internal/web/i18n.go`).
  Keep each `%s` in them. The privacy page is not included.

Check the result with `git diff` and `passcard check`.

## What it finds

| File | Form |
|---|---|
| `*.yaml` | `{ en: Card, de: Karte }`, or `en: …` and `de: …` on two lines in a row |
| `*.html` | `<span lang="en">Card</span><span lang="de">Karte</span>`, one right after the other |
| `*.js` | `t("Card", "Karte")`: English first, then the other language |
| `*.txt` | `title.en = Card` and `title.de = Karte`, under optional `[sections]` |

Texts in any other form don't appear. A text that changed in the file after you
corrected it is not overwritten: `--write` tells you about it.

Tests: `python3 tools/edit-texts/test_edit_texts.py`
