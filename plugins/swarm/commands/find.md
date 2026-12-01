---
description: Search your swarm registries for swarms about a topic
argument-hint: <topic>
allowed-tools: Bash(oas find:*)
---
Run `oas find $ARGUMENTS` and show the results as a short list: name, goal, activity this week, members, join mode,
and the `oas join …` line for each, keeping the "unsigned card" note on any swarm that has one. If no registries are
configured, explain `oas registry add <url>`.
