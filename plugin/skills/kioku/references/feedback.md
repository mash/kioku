# Feedback for Kioku

When the user asks you to post feedback, create an Issue in the public `mash/kioku` repository. Do not post merely because the user wants to discuss implementation. Kioku authentication, a namespace, and an original URL are not required.

- Use a title in the form `[Feedback] <short description of the problem>`. Briefly describe the expected and actual behavior, circumstances, and any known environment details. Distinguish user reports, directly verified facts, and possible causes. Do not invent missing information.
- Generalize the report without including the full conversation, credentials, personal information, private namespaces, source URLs, Wiki contents, or local paths. Ask for confirmation only if the issue cannot be described publicly. Do not reconfirm an ordinary posting request.
- Write the body to a temporary Markdown file, then replace the sample title and absolute path below with the actual values. Always use `--repo` to avoid posting to the active repository. Apply the existing `feedback` label.

```sh
gh issue create --repo mash/kioku --label feedback --title '[Feedback] Wiki link was missing' --body-file /absolute/path/feedback.md
gh issue view <number> --repo mash/kioku --json url,title,body,labels
```

If `gh` is unavailable, use an available GitHub integration to create the Issue and apply the `feedback` label. If creation succeeds, verify the returned Issue URL and give the user a link.
If authentication or permissions are insufficient, or creation clearly failed, report that it was not posted and return the draft. If the result is unknown, check your recent Issues against the body and time, and do not repost until you can verify the result. If creation succeeds but reading the Issue fails, report the URL and say verification is incomplete.
Do not modify other Issues or run Kioku `put`. Delete the temporary file after posting, or after returning the draft on failure.
