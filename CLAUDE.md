@AGENTS.md

## Claude Code notes

- Use `make` targets rather than ad-hoc commands; they match CI.
- Shared skills, agents and hooks come from the `harness@ai-harness` plugin (TDD loop,
  architecture review, test audit, format on edit, .env protection). Only project-specific skills
  live in `.claude/skills/`.
- When a store's parser breaks, reproduce it with a saved fixture before touching the parser.
