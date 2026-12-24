# Extras

An extra is a small site of your own inside your card: a portfolio, a photo
page, a toy. passcard serves it, puts a button on the Card and leaves the rest
to you. The code lives with your content, not in passcard.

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
    title: { en: Say hello, de: Sag hallo }   # label of the button
    public: false                   # default: only Pass holders can open it
```

The example is in [`example/content/extras/hello`](../example/content/extras/hello).

## Addresses

An extra is served at `/{lang}/x/{id}/`, once per site language. Use relative
addresses for its files. Read the language from the path if you need it:

```js
const lang = location.pathname.split("/")[1];
```

`../../` leads back to the Card. Without a Pass, a non-public extra leads to the
access request form. File names starting with a dot are not served.

## What an extra may do

- Run its own script and style **files**. Inline `<script>`, `<style>` and
  `style="…"` are blocked; setting `element.style` from a script works.
- Load only its own files. Nothing from other sites, and nothing from the rest
  of your card.
- Use `localStorage`. Choose a prefix for your keys.
- Not submit forms, open windows or frame pages. This keeps it away from the
  Owner app.

Only add code you trust: it runs on your card's own address.

## Logging

An extra can add a line to the log of the visitor's Pass:

```js
fetch("event", { method: "POST", body: "finished:level-1" });
```

The name has up to 60 lowercase letters, digits, `:`, `_` and `-`. It shows on
the Pass page as "hello: finished:level-1". Nothing is logged for visitors
without a Pass. Opening the extra is counted in Stats and logged for Passes
automatically.
