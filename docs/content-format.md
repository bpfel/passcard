# Content format

passcard has no personal data of its own. Everything about the Owner lives in a
**content directory**, kept in its own private repository and mounted read-only
into the container at `/content` (set `PASSCARD_CONTENT` to change that).

```
content/
├── profile.yaml   required
├── extras/        optional, your own pages: see extras.md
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
| `owner.photo` | file path | Optional. A `.jpg`, `.png` or `.webp` anywhere in the content directory, about 1600 pixels wide. Takes the avatar's place on a Pass holder's Card. Never public; the Public Card shows no picture. |
| `links[]` | `{label, url}` | Shown in the footer. `url` must be absolute `https://`. LinkedIn and GitHub links appear as icons, others as their label. |
| `spoken_languages[]` | `{name: Text, level: Text, flag}` | `flag` is optional (`de`, `en`, `fr`, `it`): the Card then shows a flag instead of the name. |
| `extras[]` | `{id, title: Text, verb: Text, text: Text, image, public, cv}` | Optional pages of your own, see [extras.md](extras.md). |
| `notfound_note` | Text | Optional text for the "not found" page, instead of the standard one. |
| `cv[]` | section | `{title: Text, entries: [...]}` |
| `cv[].entries[]` | entry | `title`, `org`, `place`, `from`, `to` (omit: ongoing), `summary`, `highlight` (shown on the Card), `details` (Full only), `url` (optional https link on the title) |
| `cv_pdf` | translatable file name | Optional. A PDF in the content directory, downloadable by Pass holders only: one for all languages, or one per language (`{ en: cv-en.pdf, de: cv-de.pdf }`). |
| `cv_pdf_name` | translatable | File name for the download (default `CV.pdf`). |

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

Anyone sees the Card. The CV and contact details need a Pass; without
one, the CV address leads to the access request form.

Public pages are built from a projection that has no field for Full-only data
(`internal/public`). The test suite renders every Public page from the example
content, which plants `FULL-ONLY` markers, and fails if one shows up.
