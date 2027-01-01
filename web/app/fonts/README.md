# The site's fonts

The WOFF2 files Google Fonts served `next/font/google` for the site on 2026-12-04, kept here so that a build fetches
nothing and every build serves the same bytes. `fonts.ts` declares each with the `unicode-range` Google's CSS gave it,
from these requests (with the Chrome user agent `next/font/google` sends, for WOFF2):

- Bricolage Grotesque 1.001 (Google Fonts v9), weights 600, 700 and 800:
  `https://fonts.googleapis.com/css2?family=Bricolage+Grotesque:wght@600;700;800&display=swap`
- Inter 4.001 (v20), weights 100 to 900: `https://fonts.googleapis.com/css2?family=Inter:wght@100..900&display=swap`
- JetBrains Mono 2.211 (v24), weights 400 and 500:
  `https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500&display=swap`

Each family is under the SIL Open Font License 1.1, in its `*-OFL.txt` (from google/fonts' `ofl/<family>/OFL.txt`).

| File | Bytes | Source |
|---|---|---|
| `bricolage-grotesque-vietnamese.woff2` | 8,652 | https://fonts.gstatic.com/s/bricolagegrotesque/v9/3y9H6as8bTXq_nANBjzKo3IeZx8z6up5BeSl5jBNz_19PpbpMXuECpwUxJBOm_OJWiawDFXphjhQYrcK.woff2 |
| `bricolage-grotesque-latin-ext.woff2` | 18,740 | https://fonts.gstatic.com/s/bricolagegrotesque/v9/3y9H6as8bTXq_nANBjzKo3IeZx8z6up5BeSl5jBNz_19PpbpMXuECpwUxJBOm_OJWiawDVXphjhQYrcK.woff2 |
| `bricolage-grotesque-latin.woff2` | 41,236 | https://fonts.gstatic.com/s/bricolagegrotesque/v9/3y9H6as8bTXq_nANBjzKo3IeZx8z6up5BeSl5jBNz_19PpbpMXuECpwUxJBOm_OJWiawA1XphjhQYg.woff2 |
| `inter-cyrillic-ext.woff2` | 25,844 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa2JL7W0Q5n-wU.woff2 |
| `inter-cyrillic.woff2` | 18,744 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa0ZL7W0Q5n-wU.woff2 |
| `inter-greek-ext.woff2` | 11,272 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa2ZL7W0Q5n-wU.woff2 |
| `inter-greek.woff2` | 19,044 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa1pL7W0Q5n-wU.woff2 |
| `inter-vietnamese.woff2` | 10,280 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa2pL7W0Q5n-wU.woff2 |
| `inter-latin-ext.woff2` | 85,272 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa25L7W0Q5n-wU.woff2 |
| `inter-latin.woff2` | 48,432 | https://fonts.gstatic.com/s/inter/v20/UcC73FwrK3iLTeHuS_nVMrMxCp50SjIa1ZL7W0Q5nw.woff2 |
| `jetbrains-mono-cyrillic-ext.woff2` | 1,664 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPx3cwgknk-6nFg.woff2 |
| `jetbrains-mono-cyrillic.woff2` | 8,892 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPxTcwgknk-6nFg.woff2 |
| `jetbrains-mono-greek.woff2` | 6,800 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPxPcwgknk-6nFg.woff2 |
| `jetbrains-mono-vietnamese.woff2` | 5,872 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPx_cwgknk-6nFg.woff2 |
| `jetbrains-mono-latin-ext.woff2` | 11,596 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPx7cwgknk-6nFg.woff2 |
| `jetbrains-mono-latin.woff2` | 31,340 | https://fonts.gstatic.com/s/jetbrainsmono/v24/tDbv2o-flEEny0FZhsfKu5WU4zr3E_BX0PnT8RD8yKwBNntkaToggR7BYRbKPxDcwgknk-4.woff2 |

`lib/og.tsx` draws the link previews with the TrueType files Google Fonts serves a user agent it doesn't know (the
renderer reads no WOFF2), whole fonts of one weight each. It draws only what these draw: text none of them has a
glyph for (Chinese, Japanese, Korean, emoji) is left out of the picture, since the renderer would otherwise fetch a
font for it from Google as the card is drawn.

| File | Bytes | Source |
|---|---|---|
| `bricolage-grotesque-800.ttf` | 82,332 | `css2?family=Bricolage+Grotesque:wght@800`: https://fonts.gstatic.com/s/bricolagegrotesque/v9/3y9U6as8bTXq_nANBjzKo3IeZx8z6up5BeSl5jBNz_19PpbpMXuECpwUxJBOm_OJWiaaD30YfKfjZZoLvZvlyM0.ttf |
| `inter-400.ttf` | 324,820 | `css2?family=Inter:wght@400`: https://fonts.gstatic.com/s/inter/v20/UcCO3FwrK3iLTeHuS_nVMrMxCp50SjIw2boKoduKmMEVuLyfMZg.ttf |
| `inter-800.ttf` | 327,324 | `css2?family=Inter:wght@800`: https://fonts.gstatic.com/s/inter/v20/UcCO3FwrK3iLTeHuS_nVMrMxCp50SjIw2boKoduKmMEVuDyYMZg.ttf |
