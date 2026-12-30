# Content format

passcard has no personal data of its own. Everything about the Owner lives in a
**content directory**, kept in its own private repository and mounted read-only
into the container at `/content` (set `PASSCARD_CONTENT` to change that).

```
content/
├── profile.yaml   required
├── extras/        optional, your own pages: see extras.md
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
| `owner.photo` | file path | Optional. A `.jpg`, `.png` or `.webp` anywhere in the content directory, about 1600 pixels wide. Shown on a Pass holder's Card. Never public; the Public Card shows no picture. |
| `owner.photo_phone` | file path | Optional. The same photo in 4:5, about 900 pixels wide: phones show it instead. |
| `links[]` | `{label, url}` | Shown in the footer. `url` must be absolute `https://`. LinkedIn and GitHub links appear as icons, others as their label. |
| `spoken_languages[]` | `{name: Text, level: Text, flag}` | `flag` is optional (`de`, `en`, `fr`, `it`): the Card then shows a flag instead of the name. |
| `extras[]` | `{id, title: Text, image, public, cv}` | Optional pages of your own, see [extras.md](extras.md). |
| `notfound_note` | Text | Optional text for the "not found" page, instead of the standard one. |
| `terms` | see below | Optional. What a visitor agrees to before a Pass opens anything. |
| `cv[]` | section | `{title: Text, entries: [...]}` |
| `cv[].entries[]` | entry | `title`, `org`, `place`, `from`, `to` (omit: ongoing), `summary`, `highlight` (shown on the Card), `details` (Full only), `url` (optional https link on the title) |
| `cv_pdf` | translatable file name | Optional. A PDF in the content directory, for Pass holders only. The Card then offers it as a download, and there is no CV page. One for all languages, or one per language (`{ en: cv-en.pdf, de: cv-de.pdf }`). |
| `cv_pdf_name` | translatable | File name for the download (default `CV.pdf`). |

### Terms

With `terms`, a Pass link first shows a page with your terms, such as a confidentiality agreement. Nothing opens, and nothing about the Pass is stored, until the visitor presses the button. Each device is asked once, again after a year, and again whenever the wording changes.

```yaml
terms:
  title: { en: Before you come in, de: Bevor du eintrittst }
  intro: { en: "…", de: "…" }
  points: [ { en: "…", de: "…" } ]   # numbered
  notes: [ { en: "…", de: "…" } ]    # paragraphs below
  agree: { en: I agree, de: Einverstanden }   # the button
  keep_years: 4                      # how long the proof is kept, 1 to 20
```

The proof (time, Pass and label, device, rough place, language, exact wording) is on the Pass's page in the Owner app. It is kept apart from the Pass's log, and the privacy notice mentions it. The engine gives no legal advice: have your wording checked.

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
