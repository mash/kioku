# Read progress and evidence

In remote mode, follow the read and write procedure in [remote.md](remote.md).
Here, `kioku` refers to the CLI path defined in [SKILL.md](../SKILL.md).
Start CLI calls with `kioku -n "$NAMESPACE"`.

## Read and submit during work

Before starting multi-stage work, on completing a milestone, and when blockers, direction, or next steps change, check recorded progress and the evidence behind decisions.

1. Read the local Wiki index and relevant progress and decision pages.
   Pull if you need fresh content. Answer from what you can verify about ungenerated material or other conversations.
   Mark anything you cannot verify as unconfirmed. Do not call an older copy current.
2. If you create or update a progress document that the user authorized sharing, submit it according to [capture.md](capture.md).
   In Claude Code local mode, let capture handle documents whose sources are registered automatically. In other environments, submit the full original text and its original HTTPS URL.
   Do not create conversation summaries, work events, or failure records just to submit them to Kioku.
3. If there is no original HTTPS URL, use the local-source procedure in [capture.md](capture.md).
   Do not invent a URL or publish a document solely to obtain one.
   Do not overwrite the user's goals or other members' status based only on observations in this conversation.
4. If the user asks for immediate generation and local-mode credentials allow writes, generate.
   After `kioku -n "$NAMESPACE" generate --wait`, check status and the retrieved Wiki.
   Report only what was generated. In remote mode, wait for automatic generation about 10 seconds after the last put.

Answer “Where do things stand?” from the saved Wiki and original sources.
Distinguish accepted source material from a published Wiki.
Do not treat local state.json, HTML, or the history directory as the authoritative record of progress.

## Display and publishing

Use open to open the authenticated Kioku web viewer.

When useful, create a diagram in the conversation or temporary HTML from the evidence.
It is a display copy, not the authoritative record for next time.
Escape HTML text. Use only HTTP and HTTPS source links.
Do not include external scripts. If you cannot verify the display, say it is unverified.

If the user has authorized an Artifact or Sites publication destination and tools are available, you can update the same destination.
If you also submit the published document to Kioku, follow [capture.md](capture.md).
Silence is not approval for a pending decision, production action, or external submission.
