# Configure and generate Views

1. For an HTML View, read the [output rules](view-output.md) before drafting a prompt. Specify what to show, the Wiki evidence, the display order, and any optional files you need. Start with a few paragraphs or a short list.
2. Confirm the project through the normal selection procedure and use `kioku -n NAMESPACE view list` to find the slug. Use `kioku -n NAMESPACE view show SLUG` to read the current settings and latest generation status.
3. Using a project owner's login, save the UTF-8 prompt to a file and run `kioku -n NAMESPACE view set --prompt-file FILE SLUG`. Keep the existing View title. Create new Views on the web project page. The reserved slug `wiki` configures how the Wiki Markdown is organized. The HTML output rules apply to the other Views.
4. Wait for project generation with `kioku -n NAMESPACE generate --wait`. After Wiki processing, Views are generated in creation order within the remaining budget. Regular Views can be generated even with an empty inbox if a Wiki already exists. The Wiki prompt is used the next time the Wiki is generated. Views after a failed View are skipped.
5. Check the wait output for each View's status and errors. For a later check, use `view show SLUG`. For the whole generation, use `job status JOB_ID`. For validation errors, revise the prompt for the listed file, element, or attribute. Use the status and reason to distinguish skips or stops due to budget from a timeout or invalid generation output.

Replace `kioku` in examples with the absolute CLI path provided by the plugin. For remote reads, use `view_list` and `view_read`. The owner can save settings under “View settings” on the web.
