# Graders

A Grader scores every run of one agent against a fixed set of questions. When a run ends, a decision model reads the run and answers each question. The answers give the run a verdict, and the verdicts of recent runs show whether the agent is still doing its job.

Graders are declared as `Grader` resources in Git, next to the agent they score. The console shows their results but cannot create one. See [create a Grader](../guides/create-a-grader.md) to define one.

## Questions

Each question asks one fact about a run and has one of three types:

| Type | The model answers | Passes when the answer is |
| --- | --- | --- |
| `boolean` | Yes or no | `expect` |
| `choice` | One of a list of options, or `none` | In `accept` |
| `scale` | One level on an ordered range | In `accept` |

A `choice` or `scale` question can skip runs it does not apply to. List the answers that skip it in `skipOn`, such as `no-review` on a question about review findings. A skipped question does not affect the run's verdict.

A Grader can also set `appliesWhen`, a yes or no question that decides whether a run is graded at all.

## Verdicts

The model gives each answer a probability. The threshold turns it into a verdict, 0.7 to pass and 0.3 to fail by default, and a question can set its own.

| Verdict | When |
| --- | --- |
| `pass` | The probability is at or above the pass threshold |
| `fail` | The probability is at or below the fail threshold |
| `uncertain` | The probability is between the two |
| `skipped` | The run gave a `skipOn` answer |

The run's verdict is the worst of its questions. `fail` beats `uncertain`, and `uncertain` beats `pass`.

## Grades

A grade is a run's result for one Grader. Every run is graded when it ends, however it ends. A Grader only grades runs that end after it is applied.

| Status | Meaning |
| --- | --- |
| `graded` | The run has a verdict |
| `not_applicable` | `appliesWhen` was not met, or every question was skipped |
| `applies_uncertain` | The model was unsure whether `appliesWhen` was met |
| `too_large` | The run's events do not fit the decision model's input window |
| `error` | Grading failed, or the tenant's budget was spent |

Each grade is a call to the decision model and counts against the tenant's budget.

## Standing

A Grader passes when the share of its last 30 graded runs that passed meets its `minPassRate`. An `uncertain` run counts against it.

| Status | Meaning |
| --- | --- |
| `passing` | The pass rate is at or above `minPassRate` |
| `failing` | The pass rate is below `minPassRate` |
| `not_enough_runs` | Fewer than 15 graded runs |
| `no_minimum` | The Grader sets no `minPassRate` |

A change to a Grader's `model`, `threshold`, `appliesWhen` or `questions` makes a new version, and kora regrades the last 30 graded runs under it. Grades from earlier versions are kept.

## Access

Anyone who can read an agent's runs can read its grades. Graders of a [delegated](identity.md#delegated-agents) agent also need `agents:delegated:read`.

## Related decisions

- [Graders](../adr/2026-11-19-graders.md)
- [Decision models and the System One API](../adr/2026-10-10-systemone-decision-models.md)
