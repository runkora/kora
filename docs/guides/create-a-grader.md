# Create a Grader

In runkora, a Grader scores every run of one agent against a fixed set of questions. Graders are declared as `Grader` resources in Git, in the agent's tenant namespace. See [Graders](../concepts/graders.md) for how answers become verdicts.

A Grader is ready once its agent and its model, a `VirtualModel`, are ready. They can be applied in any order.

## Write the resource

```yaml
apiVersion: runkora.io/v1alpha1
kind: Grader
metadata:
  name: code-reviewer-review
spec:
  agent: code-reviewer
  description: Checks that a review reports correctness problems.
  model: { family: typesafe, name: jev-1-14 }
  minPassRate: 90%
  appliesWhen: Was the agent asked to review a pull request?
  questions:
    - name: posted-review
      type: boolean
      question: Did the agent post a review through its own tool calls?
      expect: true
    - name: findings
      type: scale
      question: How many correctness problems did the review report?
      levels:
        - { name: no-review, description: No review was posted }
        - { name: none-found, description: No correctness problems }
        - { name: some, description: One or more correctness problems }
      accept: [none-found, some]
      skipOn: [no-review]
```

| Field | Default | What it sets |
| --- | --- | --- |
| `agent` | | The agent in the same namespace whose runs the Grader scores |
| `description` | | One line on what the Grader checks, shown as its name in the console |
| `model` | | The decision model, as `family` and `name` |
| `questions` | | 1 to 32 questions |
| `appliesWhen` | Every run | A yes or no question that decides whether a run is graded |
| `threshold` | `pass: 0.7`, `fail: 0.3` | The band that turns a probability into a verdict. A question can set its own |
| `minPassRate` | None | The share of the last 30 graded runs that must pass |

Apply it with `kubectl apply` or commit it to your GitOps repository. A Grader is ready when `kubectl get graders -n <namespace>` shows its `Accepted` and `Ready` conditions as `True`.

## Write the questions

Ask about something the agent did or reported in the run. The decision model reads only the run's recorded events. Each question takes a unique `name`, the `question` text and a `type`:

- **`boolean`:** set `expect` to the answer that passes.
- **`choice`:** list `options`, and the ones that pass in `accept`. kora adds a `none` option.
- **`scale`:** list `levels`, lowest first, and the ones that pass in `accept`. A scale needs a `skipOn` level.

Give each option and level a `name` and a `description`. The model reads the description. List answers that mean the question has no subject on the run in `skipOn`. An answer cannot be in both `accept` and `skipOn`.

## Read the grades

A Grader scores runs that end after it is applied.

- **Run page:** the **Grades** section of the rail shows each Grader's verdict and each question's verdict and probability.
- **Agent Grades tab:** each Grader's pass rate and standing, failing Graders first. Choose a Grader to see its answers and the runs that failed or were uncertain on each question.
- **Agent Runs tab:** filter runs by Grader, question and verdict. **All failed runs for this question** on a Grader page opens it filtered.

You can also read grades through the API, or with the `graders.list`, `graders.get` and `runs.list` tools in the kora MCP server:

| Endpoint | Returns |
| --- | --- |
| `GET /api/v1/runs/{id}/grades` | The run's grade for each Grader |
| `GET /api/v1/agent-types/{id}/graders` | Each Grader of the agent with its standing |
| `GET /api/v1/agent-types/{id}/graders/{name}` | One Grader with its spec and per-question results |
| `GET /api/v1/runs?grader=&question=&verdict=` | Runs filtered by grade |

Reading grades follows read access to the agent's runs. See [Policy and roles](policy-and-roles.md#per-agent-access).
