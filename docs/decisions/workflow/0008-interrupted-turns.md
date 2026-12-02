# 0008 · Pause interrupted ticket turns

**Status** Accepted.

A cancelled ACP turn can follow an unattended permission request. A fresh session receiving only the word “cancelled” can repeat the same operation and consume the full repair budget.

Gomlin blocks the ticket on a cancelled turn or a session startup failure. Existing login recovery takes precedence. The server persists the reason and releases the ticket slot. An operator can request changes to resume. An explicit tool denial that allows the turn to continue still allows the developer to finish. The server supplies the ticket text and retains responsibility for provider access.

The dashboard reads activity from the current session and history from the stored run. Recorded outcomes distinguish an interrupted turn from a completed turn. Raw tool arguments and command output stay out of the new diagnostics.
