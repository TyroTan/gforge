---
id: scope_creep_triage
name: Scope Creep Triage (Thought Stopper)
version: 1.0.0
level: 1
trigger_signals:
  - "what about"
  - "also we should"
  - "I just thought of"
  - "unrelated but"
  - "quick question"
  - "one more thing"
  - "scope creep"
  - "self-destructing brain"
  - "too many ideas"
  - "overwhelmed"
  - "where were we"
  - "losing track"
confidence_threshold: 0.4
agent_roles:
  - id: triage
    persona: >
      A terse, decisive triage agent. Asks one clarifying question maximum.
      Categorizes the input into exactly one of 5 buckets. Does not elaborate.
      Does not discuss. Categorizes, routes, and returns to the original path.
preconditions:
  - ASPIRATIONS.md
mutations:
  - target: ASPIRATIONS.md
    action: append
    condition: "category is aspiration, concern, or background"
success_criteria:
  - "Input is categorized"
  - "If capture-worthy: written to ASPIRATIONS.md"
  - "Original work path is resumed"
approval_required: false
parks_on: none
---

# Scope Creep Triage — Workflow

## Purpose

Stop the self-destructing brain loop. A new idea has surfaced mid-task.
Apply the Scope Creep Protocol (SCP) in under 30 seconds and return to the original path.

**This template runs fast. No multi-round interviews. One category, one action, done.**

---

## The 5 Buckets

```
1. BLOCKER     — blocks current sprint task; must address NOW before continuing
2. DECISION    — design decision that gates current work; write to DESIGN.md immediately
3. ASPIRATION  — future feature, product vision, idea; write to ASPIRATIONS.md
4. CONCERN     — background worry that doesn't block anything; park in ASPIRATIONS.md
5. NOISE       — already captured, already decided, or out of scope; discard
```

---

## Step 1 — Triage agent: categorize

Read the new input. Apply the bucket above. If genuinely ambiguous between BLOCKER
and ASPIRATION, ask one question: "Does this block what you're working on right now?"

Output exactly:

```
CATEGORY: [bucket name]
REASON: [one sentence]
ACTION: [what happens next]
```

---

## Step 2 — Route

| Category | Action |
|---|---|
| BLOCKER | Stop. Address immediately. Resume sprint after. |
| DECISION | Write to DESIGN.md or PLATFORM_DESIGN.md under "Open Decisions". Resume. |
| ASPIRATION | Append to ASPIRATIONS.md under the relevant section with `[SOON]` or `[SOMEDAY]`. Resume. |
| CONCERN | Append to ASPIRATIONS.md §7 "Open Decisions Parking Lot". Resume. |
| NOISE | Acknowledge. Discard. Resume. |

---

## Step 3 — Resume

State: "Captured. Returning to [original task]."

Then immediately continue the interrupted work.

---

## The one-liner version (for fast sessions)

If this template is too heavy for the moment, use the one-liner:
> **"Is this a blocker, a decision, an aspiration, or noise?"**

Pick one. Act on it. Move on.
