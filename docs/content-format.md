# Content format

passcard has no personal data of its own. Everything about the Owner lives in a
**content directory**, kept in its own private repository and mounted read-only
into the container at `/content` (set `PASSCARD_CONTENT` to change that).

```
content/
├── profile.yaml   required
└── avatar.svg     optional, any SVG (see tools/pixel2svg.py)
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
| `owner.avatar` | file name | Optional. An `.svg` file in the content directory. |
| `links[]` | `{label, url}` | `url` must be absolute `https://`. |
| `spoken_languages[]` | `{name: Text, level: Text}` | |
| `cv[]` | section | `{title: Text, entries: [...]}` |

### CV entries

| Field | Type | Tier | Notes |
|---|---|---|---|
| `title` | Text | Public | Required. |
| `org` | string | Public | |
| `place` | Text | Public | |
| `from` | date | Public | Required. `2025-02` or `2014`. |
| `to` | date | Public | Omit while the entry is ongoing. |
| `summary` | Text | Public | One line. |
| `highlight` | bool | Public | Shows the entry among the stations on the Card. Keep it to 3–4. |
| `details[]` | Text | **Full** | Never shown on Public pages. |

Unknown fields are an error, so a typo cannot silently hide content.

## Tiers

Public pages are built from a projection that has no field for Full-only data
(`internal/public`). The test suite renders every Public page from the example
content, which plants `FULL-ONLY` markers, and fails if one shows up.
