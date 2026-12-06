@AGENTS.md

## Claude Code notes

- Use `make` targets rather than ad-hoc commands; they match CI.
- Shared skills and agents (TDD loop, architecture review, test audit) come from the shared harness
  plugin. Only project-specific skills live in `.claude/skills/`.
- When a store's parser breaks, reproduce it with a saved fixture before touching the parser.
