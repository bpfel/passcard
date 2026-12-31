# Extras

An extra is a small site of your own inside your card: a portfolio, a photo
page, a toy. passcard serves it, puts it on the Card and leaves the rest to you. The code lives with your content, not in passcard.

```
content/
├── profile.yaml
└── extras/
    └── hello/
        ├── index.html   required
        └── …            scripts, styles, images, sounds
```

```yaml
extras:
  - id: hello                       # directory name; lowercase letters, digits, dashes
    title: { en: Say hello, de: Sag hallo }   # its button on the Card
    image: img/cover.jpg            # optional, with cv: a wide picture for its tile, from this directory
    public: false                   # default: only Pass holders can open it
    cv: false                       # true: this is your interactive CV, see below
```

The example is in [`example/content/extras/hello`](../example/content/extras/hello).

## Your own interactive CV

With `cv: true`, an extra becomes the interactive CV: it gets the first tile
on a Pass holder's Card instead of a button. The classic CV stays beside it: link to
the PDF with `<a href="../../cv.pdf" download>`, or to `../../cv`, the page there is without a PDF. Only one extra can be the CV, and it cannot be public.

Downloads only work from inside the interactive CV. From other extras, link to the Card.

## Addresses

An extra is served at `/{lang}/x/{id}/`, once per site language. Use relative
addresses for its files. Read the language from the path if you need it:

```js
const lang = location.pathname.split("/")[1];
```

`../../` leads back to the Card. Without a Pass, a non-public extra leads to the
Access Request form. File names starting with a dot are not served.

## What an extra may do

- Run its own script and style **files**. Inline `<script>`, `<style>` and
  `style="…"` are blocked; setting `element.style` from a script works.
- Load only its own files. Nothing from other sites, and nothing from the rest
  of your card.
- Use `localStorage`. Choose a prefix for your keys.
- Not submit forms, open windows or frame pages.

**Extras are trusted code.** passcard assumes that whoever sets up the card also
writes or chooses its extras, so they are one and the same Owner. An extra runs
on the card's own address, the same as the Owner app: its script could read
what that app keeps on the device (for example the offline copies of Passes and
the Contact Card) and send it off by navigating away. The rules above stop
mistakes, not a hostile extra. Only add code you have read, including any
library you bundle with it.

## Logging

An extra can add a line to the log of the visitor's Pass:

```js
fetch("event", { method: "POST", body: "finished:level-1" });
```

The name has up to 60 lowercase letters, digits, `:`, `_` and `-`. It shows on
the Pass page as "hello: finished:level-1". Nothing is logged for visitors
without a Pass. Opening the extra is counted in Stats and logged for Passes
automatically.

## Who is looking

An extra can greet the visitor by the label or the company of their Pass:

```js
const { label, company } = await (await fetch("visitor")).json();   // both "" without a Pass
```

The label is the one you gave the Pass in the Owner app, which the visitor also
sees on the Card. The company has its own field there and is empty unless you
fill it in. A Pass from an Access Request is labeled "Name, Company", and its
company is what the visitor typed. Set both with `textContent`, never as HTML.

## Noticing a new version

The files of an extra are sent with `Cache-Control: no-cache`, so a page that is
loaded or reloaded is always current. A page that stays open keeps what it
loaded. To offer a reload after a deploy, an extra can compare its version now
and then:

```js
const { version } = await (await fetch("version", { cache: "no-store" })).json();
```

The version is a fingerprint of the extra's files (names and contents) as the
server read them at startup: a deploy that changes any file changes it, a
restart without changes keeps it. Keep the first answer and offer a reload when
a later one differs; while the server restarts, the request fails, so try again
later. Don't reload by yourself: the visitor may be in the middle of something.
