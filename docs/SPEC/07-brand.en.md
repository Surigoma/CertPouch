# Brand and documentation specification

[日本語](07-brand.md)

## Basics

| Item | Value |
| --- | --- |
| Name | CertPouch |
| Tagline | Private certificates, delivered simply. |
| Category | DNS / Private PKI / Certificate Distribution |
| Direction | Friendly Infrastructure |
| Impression | Approachable, practical, trustworthy, easy to handle |
| License | MIT |

## Expression

Present CertPouch as a small, dependable infrastructure tool.

- **Motifs:** a pouch or small container, a certificate, a modest check mark or shield.
- **Avoid:** complex padlocks, aggressive cyber imagery, excessive gradients or neon, and anything resembling enterprise CA vendors.

| Use | Color |
| --- | --- |
| Primary / Deep Navy | `#142D40` |
| Accent / Soft Teal | `#39B8A5` |
| Background / Off White | `#F4F7F7` |
| Secondary / Slate Blue | `#A8C7D2` |
| Text / Dark Slate | `#263746` |

- Inter is the first-choice font, with system sans-serif as the fallback.
- The wordmark uses Medium or Semibold and avoids overly decorative typefaces.

## Brand assets

| Path | Role |
| --- | --- |
| `assets/logo.svg` | Primary logo, horizontal layout for the README |
| `assets/logo-dark.svg` | For dark themes |
| `assets/logo-light.svg` | For light themes |
| `assets/icon.svg` | Square icon source |
| `assets/icon-512.png` | 512×512 raster icon |
| `assets/social-preview.svg`, `assets/social-preview.png` | 1200×630 social preview |

- SVG is the primary source, and icon backgrounds are transparent.
- The artwork is original and includes no third-party trademarks.

## README and public description

- The README covers the purpose, the DNS/PKI/distribution/deployment features, the architecture, the CLI, security, design principles, operational acceptance, and the MIT license.
- Both the Japanese and English READMEs link to the first deployment guide and the detailed specifications.
- The documentation site is published on GitHub Pages and uses the Primary and Accent colors above. See the [documentation site](../release-and-acceptance.en.md#documentation-site).

## Writing documents

- Japanese user guides (`docs/*.md`) use the polite です・ます style; specifications (`docs/SPEC/`, `docs/HANDOFF.md`) use the plain である style. English documents use plain, direct prose.
- Each document starts with a short statement of its purpose and prerequisites.
- Do not cram everything into one paragraph: use numbered lists for steps, tables for conditions and mappings, and bullet lists for parallel items.
- Keep each document within 300 lines per topic.

**Japanese and English documents**

- The Japanese document is the source, and the English version is `<name>.en.md` in the same directory. `README.md` and `SPEC.md` are written in English first, with `README.ja.md` and `SPEC.ja.md` as their Japanese versions.
- When changing content, update both languages in the same piece of work.
- Put a link to the other language at the top of each document (`[English](<name>.en.md)` or `[日本語](<name>.md)`).
- Links in English documents point to English documents and their anchors.
