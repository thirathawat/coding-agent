# Contribute to Coding agent

Bug reports, suggestions, and pull requests are welcome. Before you start a large
change, [open an issue][issues] to discuss it.

## Set up the project

1.  Install [Go](https://go.dev/doc/install), at the version in [`go.mod`](go.mod)
    or later, and [golangci-lint][golangci-lint], at the version in
    [`ci.yml`](.github/workflows/ci.yml).
1.  Clone the repository:

    ```sh
    git clone https://github.com/thirathawat/coding-agent.git
    cd coding-agent
    ```

You don't need an API key. The tests use a server that imitates the Claude API.

## Code layout

The code has the following packages:

| Package | Responsibility |
| --- | --- |
| `main` | Reads the options and connects the parts |
| `internal/agent` | Has the conversation with Claude, and asks for permission before actions |
| `internal/tool` | Finds, reads, and changes files, and runs commands |
| `internal/skill` | Loads the skills of a project |
| `internal/terminal` | Shows the conversation, and asks the user |
| `internal/lineedit` | Lets the user edit a line |
| `internal/printable` | Makes text safe to show in a terminal |
| `internal/claudetest` | Imitates the Claude API for tests |
| `internal/ttytest` | Runs programs in a pseudo-terminal for tests |

## Make a change

An action that changes something, or that reads outside the project, must ask for
permission. The question must show what the action does.

1.  Add a test that fails without your change. For the interactive mode, use a
    pseudo-terminal, as in [`interactive_test.go`](interactive_test.go).
1.  Make the change.
1.  If the behavior changes, update the [README](README.md).
1.  Run the same checks as CI:

    ```sh
    make test
    make lint
    make vuln
    ```

1.  Open a pull request that explains what changes and why.

[golangci-lint]: https://golangci-lint.run/docs/welcome/install/
[issues]: https://github.com/thirathawat/coding-agent/issues
