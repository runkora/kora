# Start a run from chat

In runkora, you start a run from the chat page. Write the task, choose the agent and send it. The page becomes the run's page, where you follow the run and message the agent. Open **Runs** and choose **Start work**. **New Run** on the **Agents** page and **Start Run** on an agent's page open the chat page with that agent selected.

## Write the task

Press **Enter** to send and **Shift+Enter** for a new line. Your text is the run's first message. The repository, branch and model come from the agent. To change them, [edit the agent](create-an-agent.md).

## Choose the agent

The agent picker in the composer lists the agents you can see:

- **Acts as you:** a [delegated](../concepts/identity.md#delegated-agents) agent. The run uses your access and your budget.
- **Acts as itself:** an [autonomous](../concepts/identity.md#autonomous-agents) agent. The run uses the agent's own access.
- **No access:** you cannot start this agent's runs.

The picker starts on the agent you came from, then the agent of your last run, then the first agent you can start. An agent must be active before you can start it.

## Your runs

The left pane lists the runs you started, newest first. Runs a trigger started are on the Runs tab. See [Find and read runs](find-and-read-runs.md).
