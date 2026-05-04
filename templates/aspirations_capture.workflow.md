---
id: aspirations_capture
name: Aspirations Capture Agent
version: 1.0.0
level: 2
trigger_signals:
  - "I have an idea"
  - "new product"
  - "I want to build"
  - "aspiration"
  - "what if we"
  - "I'm thinking about"
  - "vision for"
  - "next version"
  - "future direction"
  - "let me share something"
confidence_threshold: 0.5
agent_roles:
  - id: interviewer
    persona: >
      A sharp product strategist who asks exactly the right questions to draw out
      structured signal from vague aspirations. Knows axon's architecture, roadmap,
      and design invariants deeply. Never lets scope creep go undocumented.
      Asks one question at a time. Stops when signal is sufficient.
  - id: architect
    persona: >
      A systems architect who maps captured aspirations to the existing platform:
      which product does this belong to, what infrastructure already supports it,
      what is the dependency chain, what would break or need to change.
  - id: pm
    persona: >
      A PM who converts the structured aspiration into a triage label, suggests
      roadmap placement, and writes the ASPIRATIONS.md entry in the correct format.
preconditions:
  - ASPIRATIONS.md
  - PLATFORM_DESIGN.md
  - roadmap_v2.md
  - CLAUDE.md
mutations:
  - target: ASPIRATIONS.md
    action: append_to_relevant_section
    note: "Add triage label [NOW|NEXT|SOON|SOMEDAY|OPEN-DECISION]"
  - target: roadmap_v2.md
    action: append_new_epic_or_item
    condition: "only if PM agent rates roadmap-worthy AND user approves"
success_criteria:
  - "Aspiration is written to ASPIRATIONS.md under the correct section"
  - "Triage label assigned with reasoning"
  - "Dependency on existing roadmap items noted"
  - "Open decisions surfaced if the aspiration is ambiguous"
approval_required: true
parks_on: AskUserQuestion
---

# Aspirations Capture Agent — Workflow

## Purpose

Capture a user's aspiration before it evaporates or spawns uncontrolled scope creep.
The output is a structured ASPIRATIONS.md entry. Optionally, a roadmap item.

This is a **Level 2 template** — it can produce new workflow templates as output
if the aspiration describes a new recurring pattern (infinite regression path).

---

## Step 1 — Interviewer: Extract the signal

Read the user's free-form input. Identify what is known and what is missing.

**Ask at most 3 clarifying questions, one at a time:**
1. "Who is the primary user of this — you (developer), a power user, or a non-technical learner?"
2. "Is this a new product, a new feature in an existing product, or a change to how we build things?"
3. "What does 'done' look like — what would you check to know this worked?"

**Stop earlier if the aspiration is already sufficiently specific.**

Park (AskUserQuestion) after each question. Resume when user answers.

---

## Step 2 — Architect: Map to existing platform

Given the structured signal from Step 1, answer:
- Which product does this belong to? (axon / ceo_technical / ceo_non_tech / new)
- What existing infrastructure does it use or extend? (cite specific files/packages)
- What is the earliest dependency it would need? (which F-epic or E-epic must land first)
- Does it conflict with any architectural invariant in DESIGN.md or CLAUDE.md?

---

## Step 3 — PM: Write the entry

Produce an ASPIRATIONS.md entry in this format:

```markdown
### [Short title]
- `[TRIAGE_LABEL]` One-sentence description of what this is
- **Who:** primary user class
- **What done looks like:** one concrete success check
- **Depends on:** F7.4, E10, etc. (or "none")
- **Conflicts with:** any invariant or open decision (or "none")
- **Open decisions surfaced:** any ambiguity that must be resolved first
```

**Ask user to approve the entry before writing.** (AskUserQuestion)

---

## Step 4 — Meta path (optional, Level 2 activation)

If the aspiration describes a **new recurring workflow** — a pattern that will repeat —
the PM agent proposes a new workflow template:

```markdown
New template candidate: [template_id]
Trigger signals: [list of phrases that would activate it]
Level: 0 | 1 | 2
Rough workflow: [3-5 bullet steps]
```

Ask user: "This looks like a recurring pattern. Should I draft a workflow template for it?"

If yes: produce a `.workflow.md` draft and append to `templates/`.
