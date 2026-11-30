---
id: 20261129-033614-pubsub-snapshot-storage-and-seek-semantics
title: Pubsub snapshot storage and seek semantics
status: accepted
date: 2026-11-29
author: subagent:f223-w1
branch: factory/223
worktree: f223
affects:
  - internal/services/pubsub/**
supersedes: []
superseded_by: []
depends_on: []
journal_refs: []
tags: [pubsub, engine]
---

## Context

Issue #223 adds Pub/Sub snapshots and seek to the emulator. Real Pub/Sub
stores a snapshot as a retained backlog with an offset into it. The emulator
keeps each subscription backlog in an in-memory queue and never stores
backlogs on disk. A snapshot must therefore capture in-memory state, and a
seek must redefine which backlog entries the subscription still sees without
a durable history.

## Decision

1. A snapshot is an in-memory record: name, topic, subscription, offset,
   labels, expireTime, and createdAt. The offset is the value of the
   subscription's sequence counter at CreateSnapshot time. The record lives
   in the `pubsub/snapshots` namespace of `state.Store`. expireTime is
   stored and echoed; the emulator does not enforce expiry.
2. The per-subscription backlog and its sequence counter stay in memory.
   Both are lost on restart. Snapshots reference offsets into that backlog,
   so they are also lost on restart. The emulator does not persist or
   restore any of them.
3. Each backlog entry carries the sequence-counter value assigned when the
   message entered the queue. CreateSnapshot stores that counter value; seek
   compares it against entries.
4. Seek to a time drops every backlog entry older than that time, as if the
   messages were acked. Seek to a snapshot drops every backlog entry whose
   sequence value is at or below the snapshot offset, as if the messages
   were acked. Seek never restores messages that the backlog already
   expunged (acked or delivered past retention). Messages published after
   the offset or the seek time stay visible.

## Alternatives considered

- **Replay from a durable log.** The emulator would need an append-only
  message log per subscription and a compaction policy. Real Pub/Sub retains
  backlog across restarts, but the emulator's existing backlog is
  in-memory, and #223 does not ask for durability.
- **Copy the backlog at CreateSnapshot.** A full copy per snapshot costs
  memory proportional to snapshots times backlog, and seek would still need
  the same drop rules.

## Consequences

- Snapshots and seeks are best-effort within one emulator process. A
  restart clears topics' backlogs, subscriptions, and snapshots alike,
  which matches the existing backlog behaviour.
- Seek is destructive: messages at or below the seek point leave the
  backlog permanently. Tests must republish if they need to observe a
  message after a seek.
- expireTime is stored and echoed but not enforced: snapshots stay
  listed and readable whatever expireTime says. The emulator does not
  emulate the 7-day default expiry of unused snapshots.
