# Actilo brand guide

**Ink & Signal.** Ink text on warm paper, and one electric lime signal for the moment Actilo acts.

## Name

In the logo the name is lower case: **actilo**. In sentences it is **Actilo**. The CLI and packages are lower case: `actilo`, `@actilo/sdk`, `actilo-sdk`.

Tagline: *Talk to your PC. It does the work.*

## Idea

The cursor is the agent. The icon is a soft 3D clay cursor in Signal lime on an Ink tile: matte, rounded, lit from the top left, with a soft shadow beneath it. Three short white clay marks at its tip are the click: the moment Actilo acts. The lime dot on the **i** of the wordmark carries the same signal.

## Logo files

| File | Use |
| --- | --- |
| `actilo-app-icon.svg` | 1024 px app icon: the full clay icon, for the taskbar, installers and stores |
| `actilo-mark.svg` | The same icon for avatars and the dashboard, from 48 px |
| `favicon.svg` | 16 to 32 px: a flat lime cursor on Ink, no click marks and no shading |
| `actilo-wordmark-dark.svg` | Icon and name on dark grounds |
| `actilo-wordmark-light.svg` | Icon and name on light grounds (the i dot keeps a thin Ink ring) |
| `social-card.html` | 1280 x 640 social preview, drawn with the styles of the app. `make social-card` exports it to `site/assets/actilo-social-card.png` |

The logo files are generated from one source, so they always match. Keep clear space around the icon of one quarter of its width. Do not recolor, stretch, rotate or redraw the cursor. Below 48 px use `favicon.svg`: the clay shading and the click marks need room to read.

## Colors

| Name | Hex | Use |
| --- | --- | --- |
| Ink | `#0E1014` | Text, dark grounds, the mark tile, primary buttons |
| Graphite | `#2A2E36` | Glass panels, body text on light |
| Slate | `#5B6170` | Secondary text (6.0:1 on Paper) |
| Mist | `#E4E3DC` | Hairlines and dividers |
| Paper | `#F5F4EF` | Light grounds: dashboard, site, docs |
| Signal | `#C5F23A` | The act: the click, the i dot, a running state |

Signal is a fill, never text on a light ground. Ink on Signal is 14:1. Where a lime line must read on white (the Lens rim, a working badge), use Signal Ink `#4D7C0F`.

### Live states

| State | On dark (pill) | On light (Lens, dashboard) |
| --- | --- | --- |
| Listening | `#22D3EE` | `#0891B2` |
| Planning | `#C9CDD5` | `#5B6170` |
| Working | `#C5F23A` | `#4D7C0F` |
| Needs your OK | `#FBBF24` | `#D97706` |
| Stopped | `#F87171` | `#DC2626` |
| Done | `#4ADE80` | `#16A34A` |

Amber means "your approval is needed" and red means stop. Never use either for decoration. Design tokens live in `internal/hud/static/css/tokens.css`.

## Type

| Role | Typeface |
| --- | --- |
| Display (site, release notes, social cards) | Space Grotesk 600 |
| Text (site, docs) | Inter |
| In the app | The system font: Segoe UI Variable on Windows, SF Pro on macOS |
| Code | JetBrains Mono on the site; the system monospace in the app |

The app loads no web fonts, so it works offline and sends nothing.

## The Lens

Actilo's on-screen companion is the **Lens**: a precise reticle on the exact point being acted on, a small glass lens on a short tether beside it, and a caption in plain words with the `Esc Esc` hint. The lens never covers its target. Labels the model draws are dark glass chips sized to their text (`ui/src/core/marks.ts`). The ten states are defined once in `internal/companion` and drawn by `ui/src/core/lens.ts`.

## Voice

Plain and specific. Say what is happening and what the user can do: "Clicking Send needs your approval", not "Security alert". One idea per line. Never cute when something fails: say what stopped and what to do next. No superlatives, no invented numbers.
