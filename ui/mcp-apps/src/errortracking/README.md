# Error Tracking card

This folder holds a simple card that shows one Error Tracking error inside a chat app such as Claude. It is a starting point for design work. You can change how it looks without touching the server.

## How a card works

A card is a small web page. The chat app shows it in a sandboxed frame under the model's answer. The MCP server gives the page and the data, and the page draws the data.

```text
1. You ask the chat: "Show me error 141 in shop-api"
2. The model calls render_grafana_app
     { toolName: "error_tracking_errors_read",
       arguments: { operation: "inspect", project: "shop-api", error_id: 141 } }
3. The server reads the error from Error Tracking and answers with JSON:
     { exceptionType: "KeyError", message: "'hoodie'", eventCount: 97,
       firstSeen: "...", lastSeen: "...", latestEvent: { frames: [...] } }
4. The chat app opens the card page (dist/app.html) and passes it that JSON
5. The card draws the JSON
```

The card cannot reach Grafana itself. It gets only the JSON from step 3. The model sees a one-line summary, not the card.

## Files

You change these:

- `ErrorCard.tsx`: what the card body shows, the facts and the stack trace.
- `ErrorCard.styles.ts`: how the body looks: spacing, sizes, colors, borders.
- `RenderErrorApp.tsx`: the frame around the body: the product name, the project, and the title block.
- `../../preview/errorFixture.ts`: the sample error the preview shows. Change it to try long messages, many frames, and so on.

Leave these to an engineer:

- `types.ts` and `../../app/parseErrorResult.ts`: the shape of the JSON. If you need a field that is not there (for example the release), ask an engineer to add it on the server first.
- Everything under `../../app/` and `../../../../tools/`.

## Set up once

1. Install [mise](https://mise.jdx.dev/getting-started.html).
2. In the repository folder, run `mise install`. It installs the Node, pnpm and Go versions that the repository uses.
3. Run `cd ui/mcp-apps && pnpm install --frozen-lockfile`.

## See the card in a browser

Run this in `ui/mcp-apps`:

```sh
pnpm run dev:components
```

Open http://127.0.0.1:5186/error.html. The page shows the card with the sample error, and has buttons for dark mode and for an error with no stack trace. When you save a file, the page updates by itself.

To see the card in the same sandboxed frame that a chat app uses, run `pnpm run dev` instead and open http://127.0.0.1:5194/?scenario=errortracking. This needs Go, and it shows the built card, so run `pnpm run build:apps` and restart `pnpm run dev` after each change. Use the theme and resize buttons at the top to check both themes and a narrow width.

## Colors, type and spacing

Take every value from `getDesignTokens()` in `../design.tsx`, as `ErrorCard.styles.ts` does. Do not type a color as a hex value. The semantic colors (`colors.surface.foreground`, `colors.line.border`, and so on) change with light and dark mode on their own, so a card built from them works in both.

The card uses Grafana's own colors, not the chat app's theme colors. This is a decision for these cards.

## Before you hand it off

Run these in `ui/mcp-apps`. Each one must finish without errors:

```sh
pnpm run typecheck
pnpm test
pnpm run build
```

`pnpm run build` writes `dist/app.html`, which the server ships. Keep that file in your change.

## Make a new card

A new card needs three parts. You can do the first, and an engineer does the other two:

1. The look: a folder like this one, with a body component, a styles file, a fixture, and a preview page (`../../preview/error.html` and `error.tsx`).
2. The data: the server tool must give the JSON the card draws (`../../../../tools/errortracking_error_view.go`).
3. The wiring: the app must send that tool's result to the new card (`../../app/appHostState.ts` and `../../app/GrafanaApplication.tsx`).

## Design rules for cards

These come from the Claude, ChatGPT and Microsoft 365 Copilot design guides for MCP Apps:

- [Claude MCP Apps design guidelines](https://claude.com/docs/connectors/building/mcp-apps/design-guidelines)
- [ChatGPT UI guide](https://developers.openai.com/plugins/build/chatgpt-ui)
- [Microsoft 365 Copilot MCP Apps UI guidelines](https://learn.microsoft.com/en-us/plugins/plugin-mcp-apps-ui-guidelines)

All three guides agree on these:

- Keep the card small and focused on one task, such as "what is this error". Show more detail only in fullscreen.
- No navigation inside the card: no drill-ins, breadcrumbs or several views.

Two of the three guides agree on these:

- No scroll area inside the card. Its height grows with its content, and the chat scrolls. Claude cuts off a card that grows too tall.
- At most two actions, at the bottom of the card.
- Show a loading state.
- Do not rebuild chat features, such as a text box or suggested prompts. The chat handles follow-up questions.
- Use the design system's tokens instead of your own values.

Only the Microsoft guide says these:

- Show errors in the card with a way to recover, not only in the model's text.
- Do not show the same facts in the card and in the model's answer.

Only the Claude guide says these:

- Work in light and dark mode, and test both.
- Show at most four or five facts in a small card.
- Use visible controls (buttons, toggle chips, tabs) instead of menus and popovers. A menu can be cut off by the frame.
- Support widths from 320 px up, with no fixed widths. Tap targets are at least 44 by 44 px on a phone.
- Meet WCAG AA contrast, work with the keyboard, and give text for anything visual.
- Use skeleton blocks that match the final layout while the card loads, instead of a spinner.

Two of these rules differ from this repository today. The cards use Grafana's colors instead of the chat app's colors, and the loading state uses the shared spinner that the trace card also uses.
