# Skill and Bundle Usage - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-14  
**Last Updated:** 2026-12-14  
**Owner:** Justin Wilkin  
**Stakeholders:** Agent Owners, Skill Authors, Tenant Administrators

## Executive Summary

The Usage tab will show how often agents load a skill or a member of a bundle. A user can open the runs behind each figure and inspect the skills the agent loaded.

## Problem Statement

[Skill Bundles](skill-bundles.md) records the bundles attached to a run and the skill revisions available at startup. An agent owner can inspect that list. The list cannot tell the owner which skills the agent loaded or how often it returned to one skill.

A team may attach a bundle to a small share of its agents. Counting every run in the tenant would hide frequent use by those agents. A change to a bundle can also change the set of runs in which an agent had access to a particular skill.

## Goals

*   Measure recorded use against the runs that had the skill or bundle attached.
*   Let a skill author compare agents and inspect individual runs behind a change in usage.
*   Preserve the skill revision and the bundle membership that applied to each run.
*   Keep counts, filter choices and links within the viewer's access to runs.

## User Stories

### Review a bundle

An agent owner opens a bundle and selects Usage. The page will show the last 30 days by default. The owner can switch to 24 hours, 7 days or 90 days. The chart will group runs by UTC hour for the last 24 hours and by UTC day for longer periods. Each period includes the current partial hour or day.

The owner can sort skills and agents by name, runs with recorded use, usage rate or invocations. The table will show the highest usage rates first. The preview and the full table will use the same ordering.

### Investigate a skill

A skill author opens Usage from the skill page to see which agents and bundles account for its use. The author can follow a run to its recorded skill revision. Changing the current bundle will leave the historical record intact.

### Inspect runs

View runs will open the corresponding selection in Run history. The user can search by run ID, select several agents or skills and filter by invocation count. Values in one column match any selection. A run must match every filtered column.

The user can remove one selection or clear all filters. Sorting by start time or invocation count will apply to all matching runs before pagination. Expanding a run will list each invoked skill once with its invocation count. Open run will lead to the existing run page.

## Measures

*   A bundle's usage rate is the number of visible runs with a recorded load of at least one member divided by the visible runs with that bundle attached.
*   A skill's usage rate uses runs with that skill attached. Within a bundle the denominator includes only runs where the skill belonged to that bundle.
*   Each distinct recorded load contributes one invocation. A repeated load of the same skill in the same run increases the invocation count and leaves the run count unchanged.
*   A skill shared by two attached bundles contributes to both bundle views. The skill view counts that invocation once.
*   The chart, totals and breakdowns cover the selected period. Run history filters narrow the list independently.

## Acceptance Criteria

*   A change to a bundle partway through a period affects only runs that start with the changed membership.
*   A retry of the same event leaves the totals unchanged. A failed load contributes no invocation.
*   A run with no recorded load remains in the attachment count. The page distinguishes an empty period from a period with attachments and no recorded use.
*   A viewer cannot infer hidden runs from totals, breakdowns, filter options or history. A denied request shows the access message.
*   The page provides loading, empty, error and restricted states. All figures come from the complete visible set even when history spans many pages.

## Out of Scope

The feature will measure observed skill loads. Harnesses may preload instructions without reporting a tool call. A recorded load cannot establish whether an agent followed the instructions or improved its answer. Grading, evaluation and changes to skill delivery are separate work.
