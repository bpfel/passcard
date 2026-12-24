# Content format

passcard has no personal data of its own. Everything about the Owner lives in a
**content directory**, kept in its own private repository and mounted read-only
into the container at `/content` (set `PASSCARD_CONTENT` to change that).

```
content/
├── profile.yaml   required
└── avatar.txt     optional pixel grid (or avatar.svg); a grid also becomes the app icons
```

[`example/content/`](../example/content) is a complete, working example.

## Translatable text

Any field marked *Text* below is either a plain string, used for every language:

```yaml
title: MSc Mechanical Engineering
```

…or a map with one entry per site language:

```yaml
title: { en: Experience, de: Berufserfahrung }
```

Every Text must cover every language in `languages`, or loading fails and the
error names the field.

## `profile.yaml`

| Field | Type | Notes |
|---|---|---|
| `languages` | list | Site languages; the first one is the default. Supported: `en`, `de`. |
| `owner.name` | string | Required. |
| `owner.nickname` | string | Optional. |
| `owner.headline` | Text | Required. One line, e.g. role and employer. |
| `owner.location` | Text | Optional. Keep it at region level. |
| `owner.bio` | Text | Optional. Two sentences work best. |
| `owner.avatar` | file name | Optional. A `.txt` pixel grid (preferred: the Owner app icons are rendered from it) or an `.svg`. Grid format: see `tools/pixel2svg.py`. |
| `links[]` | `{label, url}` | Shown in the footer. `url` must be absolute `https://`. LinkedIn and GitHub links appear as icons, others as their label. |
| `spoken_languages[]` | `{name: Text, level: Text, flag}` | `flag` is optional (`de`, `en`, `fr`, `it`): the Card then shows a flag instead of the name. |
| `notfound_note` | Text | Optional text for the "not found" page, instead of the standard one. |
| `cv[]` | section | `{title: Text, entries: [...]}` |
| `cv[].entries[]` | entry | `title`, `org`, `place`, `from`, `to` (omit: ongoing), `summary`, `highlight` (shown on the Card), `details` (Full only), `url` (optional https link on the title) |
| `cv_pdf` | file name | Optional. A PDF in the content directory, downloadable by Pass holders only. |
| `cv_pdf_name` | string | File name for the download (default `CV.pdf`). |

### CV entries

| Field | Type | Tier | Notes |
|---|---|---|---|
| `title` | Text | Full | Required. |
| `org` | string | Full | |
| `place` | Text | Full | |
| `from` | date | Full | Required. `2025-02` or `2014`. |
| `to` | date | Full | Omit while the entry is ongoing. |
| `summary` | Text | Full | One line. |
| `highlight` | bool | Full | Shows the entry among the stations on the Card. Two work best: the current position and the highest degree. |
| `highlight_from` | date | Full | Start date to show on the Card instead of `from`, e.g. for the whole time at an employer. The CV keeps `from`. |
| `details[]` | Text | Full | Bullet points under the entry. |

Unknown fields are an error, so a typo cannot silently hide content.

Highlighted entries also show their title, `org` and period on the Card, which is Public.

### Contact (never Public)

```yaml
contact:
  given_name: Jane            # optional; otherwise split from owner.name
  family_name: Doe
  privacy_email: privacy@example.org   # named in the privacy notice only
  private: { mobile: "+41 79 000 00 00", email: jane@example.org }   # Full + Contact Cards
  work:                       # optional block for Contact Cards
    org: Example Corp
    title: Lead Systems Engineer
    phone: "+41 31 000 00 00"
    email: jane.doe@example.com
    address: { street: Example Street 1, postcode: "3000", city: Bern, country: CH }
```

## Tiers

Anyone sees the Card. The CV, contact details and the game need a Pass; without
one, their addresses lead to the access request form.

Public pages are built from a projection that has no field for Full-only data
(`internal/public`). The test suite renders every Public page from the example
content, which plants `FULL-ONLY` markers, and fails if one shows up.

## Game

`game: game.yaml` in the profile turns on a short branching story at `/{lang}/play`. Only Pass holders can play; it is linked from their card. It runs without JavaScript or cookies: progress (found items, endings seen) travels in the `?s=` parameter of each link. Endings and found items are logged for the Pass.

```yaml
title: { en: Be Jane for a minute, de: Eine Minute Jane sein }
intro: { en: …, de: … }            # optional, on the title page
start: desk                        # first scene
items:                             # hidden things to find (max 30)
  - { id: mug, name: { en: Coffee mug, de: Kaffeetasse }, art: mug }
scenes:
  - id: desk
    art: desk                      # optional picture
    title: { en: Monday, de: Montag }   # optional
    text: { en: …, de: … }
    find:                          # optional: an easy-to-miss link that finds an item
      item: mug
      text: { en: Something warm sits behind the monitor., de: … }
      found: { en: A coffee mug. Still warm., de: … }
    choices:
      - { text: { en: Write the filter, de: … }, to: filter }
  - id: filter
    text: { en: …, de: … }
    ending: { kind: "true", title: { en: Calm machines, de: … } }   # true | fine | dystopia
art:                               # pixel grids in the avatar format, inline
  mug: |
    palette:
    W #f4f1ea
    grid:
    .WW.
```

Loading checks that every choice leads to a scene, every scene can be reached, and every scene either has choices or is an ending (at most 30 endings). Wide scenes (for example 80×50) look best. Grids scale without smoothing.

### Achievements

Optional, purely cosmetic badges, listed at `/{lang}/achievements`. Each one has exactly one condition:

```yaml
achievements:
  - id: caffeinated
    title: { en: Caffeinated, de: Koffeiniert }
    text: { en: Found the mug., de: Die Tasse gefunden. }
    items: all            # or  item: mug  |  ending: filter  |  endings: all / true / fine / dystopia
```

An achievement is announced on the page where it unlocks. Like the rest of the game, progress lives in the link, not in a cookie. Unlocks are logged for the Pass.
