# Graders

A Grader scores every run of one agent against a fixed set of questions. When a run ends, a decision model reads the run's recorded events and answers each question, and kora turns the answers into a verdict for the run. Across the agent's recent runs, the Grader shows whether the agent is still doing its job.

Graders are declared as `Grader` resources in Git, next to the agent they score. The console shows their results but cannot create one. See [create a Grader](../guides/create-a-grader.md) to define one.

## Questions

Each question asks one fact about a run and has one of three types:

| Type | The model answers | Passes when the answer is |
| --- | --- | --- |
| `boolean` | Yes or no | `expect` |
| `choice` | One of a list of options, or `none` | In `accept` |
| `scale` | One level on an ordered range | In `accept` |

Some questions have no subject on some runs, such as a question about a review's findings on a run that posted no review. A `choice` or `scale` question lists those answers in `skipOn`. A run that gives one of them skips the question, and a skipped question does not count for or against the run.

A Grader can also set `appliesWhen`, a yes or no question that decides whether a run is graded at all.

## Verdicts

The model answers each question with a probability, p, that the run gave a passing answer. The Grader's threshold turns p into a verdict, 0.7 to pass and 0.3 to fail by default. A question can set its own threshold.

| Verdict | p is |
| --- | --- |
| `pass` | At or above the pass threshold |
| `fail` | At or below the fail threshold |
| `uncertain` | Between the two |
| `skipped` | Not scored. The run gave a `skipOn` answer |

The run's verdict is the worst of its questions. `fail` beats `uncertain`, and `uncertain` beats `pass`.

## Grades

A grade is a run's result for one Grader. kora grades every run when it ends, whether it completed, failed, ran out of budget or was terminated. A Grader only grades runs that end after it is applied.

| Status | Meaning |
| --- | --- |
| `graded` | The run has a verdict |
| `not_applicable` | `appliesWhen` was not met, or every question was skipped |
| `applies_uncertain` | The model was unsure whether `appliesWhen` was met |
| `too_large` | The run's events do not fit the decision model's input window |
| `error` | Grading failed, or the tenant's budget was spent |

Each grade is a call to the decision model and counts against the tenant's budget.

## Standing

A Grader passes or fails as a whole over its last 30 graded runs. kora compares the share of those runs that passed with the Grader's `minPassRate`. An `uncertain` run counts as graded and not as passed.

| Status | Meaning |
| --- | --- |
| `passing` | The pass rate is at or above `minPassRate` |
| `failing` | The pass rate is below `minPassRate` |
| `not_enough_runs` | Fewer than 15 graded runs |
| `no_minimum` | The Grader sets no `minPassRate` |

A change to a Grader's `model`, `threshold`, `appliesWhen` or `questions` makes a new version, and kora regrades the last 30 graded runs under it. Grades from earlier versions are kept.

## Access

Anyone who can read an agent's runs can read its grades. A [delegated](identity.md#delegated-agents) agent's Graders count runs other people started, and reading them also needs `agents:delegated:read`.

## Related decisions

- [Graders](../adr/2026-11-19-graders.md)
- [Decision models and the System One API](../adr/2026-10-10-systemone-decision-models.md)
