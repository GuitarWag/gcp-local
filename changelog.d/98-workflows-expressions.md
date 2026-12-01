Added minor
- **Workflow expression engine.** The expression dialect for workflow
  steps now evaluates to real runtime values: `${...}` interpolation
  inside strings with typed exact-interpolation (a string that is
  exactly `${...}` keeps the value's type, while surrounding text
  makes it a string template), arithmetic (`+ - * / %`) and comparison
  operators (`== != < <= > >=`), boolean logic (`and`/`or`/`not` and
  `&&`/`||`/`!`), typed literals (numbers, quoted strings,
  `true`/`false`/`null`, lists, maps), access on variables and nested
  dicts and lists (`var`, `dict.key`, `dict["key"]`, `list[i]`),
  `range(a, b)`, and `main` resolved from the environment (the parsed
  argument; binding to it lands with the executions interpreter).
