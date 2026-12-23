# Forma UI — Design System

This Elyx workspace contains **Forma UI**, a standalone, project-agnostic translucent tactile component library supporting Light (default) and Dark (`appearance=dark`) themes.

## Structure

```text
tokens/           single canonical Foundations token set (Token View):
                  - colors.elyx (Light semantic tokens: bg, fg, border, status, palette, interaction, overlay)
                  - colors-dark.elyx (@context(appearance=dark) color overrides)
                  - typography.elyx (family, weight, size, line-height)
                  - shadow.elyx (elevation shadow colors & blur radii)
                  - radius.elyx (capsule, control, card, container, board radii)
                  - space.elyx (15-step spacing scale: x1=2px to x64=128px)
foundations/      Foundations specification canvases bound to tokens/:
                  - color.elyx (Color Light & Dark side-by-side)
                  - typography.elyx (12-level editorial type scale)
                  - shadow.elyx (Default / Active / Floating / Overlay elevations)
                  - radius.elyx (Capsule / Controls / Card / Container corner radii)
                  - space.elyx (15-step spacing scale)
ui-kit.elyx       Forma UI component matrices (single file, 8 artboards)
controls/         atomic reusable components (button, input, dial, primitives, alert, navigation)
blocks/           composite reusable components (foundation-header, foundation-color, data-display, overlay)
resources/
    assets/       monochrome SVG icons (pure black strokes/fills for tinting)
    fonts/        bundled fonts (FragmentMono-Regular.ttf)
```

## Conventions

- Keep all files strictly project-agnostic with neutral placeholder copy.
- Keep pure token declarations in `tokens/` and visual specification canvases in `foundations/` and `ui-kit.elyx`.
- Run `elyx normalize -w <file>` and `elyx diagnostics` after edits.
