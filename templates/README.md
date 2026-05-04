# Workflow Template Registry

> Templates are named, versioned, deterministic workflow definitions.
> The Intent Router (BM25 MCP tool) reads the `trigger_signals` frontmatter field
> to rank templates against a query. The A2A orchestrator instantiates the matched template.
>
> **Key principle:** The trigger is non-deterministic (natural language query).
> The execution is deterministic (known steps, known tools, known mutations).

---

## Template Format

```yaml
---
id: unique_snake_case_id
name: Human Readable Name
version: 1.0.0
level: 0 | 1 | 2   # 0=tool call, 1=workflow, 2=meta (produces new templates)
trigger_signals:    # BM25-indexed; describe what queries activate this template
  - "aspiration capture"
  - "new product idea"
  - "what should I build next"
confidence_threshold: 0.6   # below this: ask clarifying question before proceeding
agent_roles:
  - id: pm
    persona: "Product manager who extracts structured requirements from vague aspirations"
  - id: architect
    persona: "Systems architect who maps ideas to existing infrastructure"
preconditions:      # .md files or state to load before execution
  - ASPIRATIONS.md
  - PLATFORM_DESIGN.md
mutations:          # what gets written on success
  - target: ASPIRATIONS.md
    action: append
  - target: roadmap_v2.md
    action: append_section
success_criteria:
  - "Aspiration is written to ASPIRATIONS.md with triage label"
  - "If roadmap-worthy: entry added to roadmap_v2.md"
approval_required: true   # AskUserQuestion gate before mutations
---
```

## Body

The body is the workflow the A2A agents execute. Written as human-readable markdown.
Agents read the body as their briefing. Each section maps to an agent role or a step.

---

## Template Levels

| Level | Description | Output |
|---|---|---|
| 0 | Direct tool call — no agents | API call, file write |
| 1 | Workflow template — A2A group executes known steps | State mutations |
| 2 | Meta-template — produces new templates as output | New `.workflow.md` file |

---

## Template Index

| ID | Name | Level | Trigger phrase example |
|---|---|---|---|
| `aspirations_capture` | Aspirations Capture Agent | 2 | "I have an idea about..." |
| `scope_creep_triage` | Scope Creep Triage | 1 | (triggered by SCP protocol) |
| `sprint_session` | Sprint Session Guru | 1 | "let's work on the sprint" |
| `md_sync_check` | Doc Sync Checker | 0 | "sync the docs" |

> Add new templates to the index above when created.
