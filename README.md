![The Go gopher dressed as a waiter, serving a glowing pull request icon on a silver tray, next to chat bubbles](./images/banner.jpg)

# Code Review Expeditor

<!-- Waiting for Google Gemini to index this repo, so the link won't lead to a 404.
[![Code Wiki](https://img.shields.io/badge/Gemini-code_wiki-007d9c?logo=googlegemini)](https://codewiki.google/github.com/needful-tee/expeditor)
-->
[![Ask DeepWiki](https://img.shields.io/badge/DeepWiki-007ec6?labelColor=gray&logoColor=white&logo=data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAACAAAAAgCAYAAABzenr0AAAACXBIWXMAAAPoAAAD6AG1e1JrAAACIUlEQVRYw%2B2XP2gUQRTGv7d3JhYWQawkIBaCVWzETos0gmAnVoKNTSoLK0E7EQQrC20sBVFBtLPQRgTBtBaKjYgIQUSxiJq7fT%2BLvCGPJZdNLt4dQj5Y3u7sznzfzLw/s9IO/icANiniCujEfWdsQgBLxAbsbraPZcmBfcAt4DNwKQsZNfEUsAB8YRV12LfA6ZHuedg7AO7ed/c%2BUBcbQhbiu%2B6wXIM6EnZWkszMJe2Ke0n6I2la0v51hFeSMLN6OwIK6jJwEBdUYb2MAxRSz6sY4geiahFgLe1Hwq6YWe3us8AN4FQQU4QM64SPY69Xyr43fADgNjAPXHb3peSsD4FDQ0VLEjAHvIhBPS6AHvA1bBO9JPAXcHFbIRtJ5yzwIQZ9CZwAusDJENIkLqsG8DpNyIZJwSUk9wLHgakcesC1JCCjiHm1kYDNOEjptCxpSVK/8f73OFLxPLAYM3oCzEX7MXf/lJbc/8kWpA4HgQdpYI9IWAbeh83whi84cHXL%2B58EPBoQhnmm94EzwE3gZ2p/Dhzdbhg%2BTaRr01x7ftb4/jBwFzjXrCvDpmLW9crVLNeR9CaapoGemb2TdCERW1tNaBNQ8jktwmozqwtpqRNtdWAjARYk39IS12ZWRX7vmJmA71nQZgi36gN7gCvAj5xc3P0jcH7kx7Ik5IC73wsh14GZsZySow5002l4Jr0b6%2Bm4eSyvpAn8lEzsx2QHo8RfUrlN%2BuPq4ksAAAAASUVORK5CYII=)](https://deepwiki.com/needful-tee/expeditor)
<!-- Uncomment when the crate is published (for now, see "publish = false" in "Cargo.toml"):
[![Crates.io](https://img.shields.io/crates/v/expeditor?logo=rust)](https://crates.io/crates/expeditor)
[![Docs.rs](https://docs.rs/expeditor/badge.svg)](https://docs.rs/expeditor)
-->
[![Codecov](https://codecov.io/gh/needful-tee/expeditor/graph/badge.svg?token=bwuHvZSWkc)](https://codecov.io/gh/needful-tee/expeditor)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/17541/badge)](https://www.bestpractices.dev/projects/17541)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/needful-tee/expeditor/badge)](https://scorecard.dev/viewer/?uri=github.com/needful-tee/expeditor)
<!-- Uncomment after the first release, which will be like https://github.com/needful-tee/versipellis/pull/150:
[![SLSA 3](https://slsa.dev/images/gh-badge-level3.svg)](https://github.com/needful-tee/expeditor/attestations)
-->

Expeditor (`expo`) unifies your Source Code Management (SCM), instant messaging, and AI platforms to accelerate code reviews and shorten time-to-merge.

- **Sync in real time:** Mirror discussions and events directly to the right people in their preferred environments.
- **Eliminate tool-hopping:** Cut the delays and chaos of jumping between disconnected apps, browser tabs, and notifications.
- **Protect deep focus:** Reduce cognitive overload by suppressing irrelevant noise and preventing context switching between PRs.

Built to adapt to any scale, `expo` handles both high-volume/low-risk and low-volume/high-risk PRs using the workflow best suited to each.

## Why Expeditor?

Modern engineering teams aren't just reviewing human code anymore. They're orchestrating AI agents that open PRs, classify risk, and audit diffs. Human engineers need to stay in the loop without drowning in notifications, becoming bottlenecks, missing critical bugs, or letting AI slop slowly rot the codebase.

Expeditor is a free, secure, self-hosted, open-source solution. It solves:

- **Notification fatigue:** High-signal, high-risk reviews stay separate from high-volume automated and AI-generated PRs.
- **AI ping-pong noise:** AI agents iterate on CI and feedback quietly, pinging humans only when their input is actually needed.
- **Stalled reviews & ambiguity:** Intelligent, real-time turn tracking replaces guesswork like _"Is it my turn, and is it ready?"_

About the name: _In restaurants, an expeditor (commonly called "expo") organizes incoming order tickets and coordinates the flow of food from the kitchen to the dining room, acting as the central link between the back-of-house (chefs and line cooks) and the front-of-house (servers and food runners)._

## Adaptive Workflows for Any Scale

Not every PR warrants a dedicated war room or belongs in a noisy firehose. Expeditor adjusts PR communication based on risk, volume, and participant type:

- **Focused PR Channels (Low-Volume / High-Risk):** Complex features, architectural changes, and sensitive code paths get a dedicated, ephemeral channel with full two-way thread syncing, reviewer membership management, and live status bookmarks. Active PR channels are grouped chronologically in your sidebar.
- **Aggregate Feeds & Triage Digests (High-Volume / Low-Risk):** Routine updates and high-throughput PRs are routed into aggregate channels or personalized triage feeds for fast turnaround without sidebar clutter.
- **Dynamic Escalation & Deprioritization:** Low-risk or AI-driven PRs can escalate into a dedicated channel if they hit an unresolved snag or need human intervention. Conversely, channel members can vote to archive a dedicated channel and continue to track its PR as part of an aggregate feed.

## Built for Human + AI Collaboration

Expeditor treats AI agents as first-class participants in the pull request lifecycle while protecting human attention:

- **AI-Generated PRs (Human-in-the-Loop):** Track PRs opened by autonomous coding agents, suppress premature pings while CI and automated checks settle, and notify human reviewers only when the PR needs their approval and is ready for it.
- **AI Code Reviewers:** Mirror actionable findings from AI review tools directly into the relevant chat thread with deep links and code formatting, while filtering out redundant bot chatter across pushes.
- **Silent Agent Awareness:** Track the actions of AI agents in the review state machine without notifying the agents themselves, since they already react to PR and repository events automatically.
