# Find and read runs

In runkora, the **Runs** tab lists every run you can see, newest first, and updates live. Each run opens as a page with what started it, what the agent did and what it cost. The console opens on this tab.

## Filter runs

Filters combine, and the URL keeps them for sharing.

- **Quick filter:** **Waiting** for `idle` runs, **Mine** for runs you started, **Active** for runs that are starting or working, and **Failed** for `failed` and `budget_exhausted` runs.
- **Agent:** runs of one agent.
- **Source:** **People** for runs no trigger started, or **Webhooks**, **Schedules** or **Events** for runs a trigger of that kind started.
- **Search:** matches the run's title, agent or starter.

Terminated runs are not listed.

## Read a run

The run page has three panes:

- **Sessions:** the run's subagents and your other runs.
- **Thread:** everything in the run, oldest first. That covers the event or message that started it, each message with its sender, and the agent's text and tool calls. A subagent's work nests under the call that started it.
- **Details:** who took part, the run's [links](../concepts/runs-and-sessions.md#run-sources), what it runs on and its spend.

On a narrow window, the side panes open from the **Sessions** and **Details** buttons.

The header shows the run's title, state, elapsed time and spend. **Trace** opens the run's trace when your install sets `traceUrlTemplate`. See [Monitor kora](monitor-kora.md).

A message from a trigger shows the event behind it, such as a pull request. Choose **Prompt from** *trigger* to read the prompt the agent received.

## Steer or stop a run

Write in the composer and press **Enter** to message the agent. A message sent while the agent works waits for its next step. The stop button ends the agent's current turn. See [Runs and sessions](../concepts/runs-and-sessions.md#working-with-a-run) for who can message, interrupt and terminate a run.

When a run ends, a closing line shows its state, duration and spend. For a run stopped by a budget, it says whose budget and when it resets. People with `platform:budgets:write` can raise the budget from there.
