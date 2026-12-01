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
2. The per-subscription backlog, its seek history and its sequence counter
   stay in memory. All three are lost on restart. The snapshot record
   itself lives in the `pubsub/snapshots` namespace of `state.Store` and
   survives a restart like the topic and subscription records it
   references, but the offset it stores points into the in-memory backlog.
3. Each backlog entry carries the sequence-counter value assigned when the
   message entered the queue. CreateSnapshot stores that counter value; seek
   compares it against entries.
4. Seek to a time drops every backlog entry published at or before that
   time, as if the messages were acked. Seek to a snapshot drops every
   backlog entry whose sequence value is at or below the snapshot offset,
   as if the messages were acked. A time seek replays the ack history:
   every history entry published after the seek time rejoins the backlog
   unacknowledged, with its original sequence value. History entries
   published at or before the seek time stay in history. Entries a seek
   dropped are gone; no seek restores them. Messages published after the
   offset or the seek time stay visible.

## Alternatives considered

- **Replay from a durable log.** The emulator would need an append-only
  message log per subscription and a compaction policy. Real Pub/Sub retains
  backlog across restarts, but the emulator's existing backlog is
  in-memory, and #223 does not ask for durability.
- **Copy the backlog at CreateSnapshot.** A full copy per snapshot costs
  memory proportional to snapshots times backlog, and seek would still need
  the same drop rules.

## Consequences

- Backlogs, seek history and sequence counters are best-effort within one
  emulator process: a restart clears them. Snapshot, topic and
  subscription records survive a restart in state.Store. A snapshot that
  outlives its backlog keeps its record, but its offset no longer points
  at a live backlog.
- Seek is destructive for entries it drops: messages at or below the seek
  point, and entries an earlier seek dropped, leave the backlog
  permanently. Acked messages return when a time seek rewinds past their
  publish time (decision 4).
- expireTime is stored and echoed but not enforced: snapshots stay
  listed and readable whatever expireTime says. The emulator does not
  emulate the 7-day default expiry of unused snapshots.
