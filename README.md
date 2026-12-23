# Coding agent

[![CI][ci-badge]][ci]
[![License: MIT][license-badge]](LICENSE)

`coding-agent` is a coding assistant for the terminal on macOS and Linux. It answers
questions about a project, edits files, and runs commands with [Claude][claude]. It asks
for your permission before it changes anything. It's written in Go.

## Before you begin

1.  Install [Go](https://go.dev/doc/install) 1.27.5 or later.
1.  Install Git, which the agent uses to find the files of a project.
1.  On Linux, make sure that Bash is installed. The agent runs commands with it.
1.  Create an API key in the [Claude Console][console]. Requests to the API cost money.

## Get started

1.  Install the command:

    ```sh
    go install github.com/thirathawat/coding-agent@latest
    ```

    Go installs it in `$(go env GOPATH)/bin` unless you set `GOBIN`. Make sure that the
    directory is in your `PATH`.

1.  Set your API key:

    ```sh
    export ANTHROPIC_API_KEY=YOUR_API_KEY
    ```

    Replace `YOUR_API_KEY` with your key.

1.  Start the agent in the directory of your project:

    ```sh
    coding-agent
    ```

1.  At the `>` prompt, describe a task:

    ```none
    Find out why the login test fails, and fix it.
    ```

1.  To quit, press Control+D.

## Permissions

The agent reads and searches the files in your project without asking, and Claude
receives what it finds. That includes files with secrets, such as `.env`. A search leaves
out the files that Git ignores, but Claude can still read those by name.

Before any other action, the agent shows what it wants to do, such as the changes in a
file, and asks you:

| Answer | Meaning |
| --- | --- |
| `y` | Allow this action once |
| `a` | Allow this kind of action until you quit |
| Anything else | Don't allow it |

Control+C and Control+D don't allow it either, and also interrupt the agent.

What `a` allows depends on the action:

| Action | What `a` allows |
| --- | --- |
| Change a file in the project | Changes to all files in the project, except in `.git` |
| Change a file in `.git` or outside the project | Changes to the same file |
| Read a file outside the project | Reading the files in the same directory |
| Run a command | The same command |

A command that you allow runs as you, with your environment, and can do anything that
you can do. That includes `ANTHROPIC_API_KEY`.

## Answer a single prompt

To use the agent in a script, set the prompt with `-p`:

```sh
coding-agent -p "Explain what this project does."
```

The agent writes only the answer to the standard output, and what it does to the
standard error. Nobody can answer questions in this mode, so the agent doesn't take
actions that need permission. To allow all of them, add `-yes`:

```sh
coding-agent -p "Fix the spelling mistakes in the README." -yes
```

Use `-yes` only where the agent can't cause damage, such as in a container.

The exit status is `0` for an answer, `1` for an error, `2` for wrong options, and
`130` after an interrupt.

## Choose a model

The default model is Claude Opus 5.6. To use another one, set its [model ID][models]:

```sh
coding-agent -model claude-sonnet-5-6
```

The model must support [compaction][compaction], because the API summarizes a long
conversation so that it can continue.

To use a gateway with an API like that of Claude, set `ANTHROPIC_BASE_URL` to its
address.

## Instructions for a project

If the project directory has an `AGENTS.md` file, the agent follows the instructions in
it.

For special tasks, add skills. A skill is a directory in `.claude/skills` with a
`SKILL.md` file, such as `.claude/skills/release-notes/SKILL.md`:

```markdown
---
description: Write release notes. Use it when the user asks for release notes.
---

Write release notes for the changes since $0. List breaking changes first.
```

Claude loads a skill when its description fits the task. To start a skill yourself,
enter `/`, its name, and any arguments:

```none
/release-notes v1.2.0
```

In the instructions, the agent replaces `$ARGUMENTS` with all arguments, and `$0`, `$1`,
and so on with a single one. If only you should start the skill, add
`disable-model-invocation: true` to the fields at the top. The agent ignores other
fields.

## Keys

| Key | Action |
| --- | --- |
| Up, Down, Control+P, Control+N | Go through the prompts of this session |
| Left, Right, Control+B, Control+F | Move the cursor |
| Home, End, Control+A, Control+E | Move to the start or the end of the prompt |
| Backspace, Delete, Control+H | Delete the character before or at the cursor |
| Control+U, Control+K | Delete to the start or to the end of the prompt |
| Control+W | Delete the word before the cursor |
| Control+L | Clear the screen |
| Control+C | Interrupt the agent, or discard the prompt |
| Control+D | Quit if the prompt is empty, or delete the character at the cursor |

You can paste a text with several lines. The prompt shows `\n` for each line end.

## Limits

*   The agent doesn't save conversations. They end when you quit.
*   A command runs for at most 10 minutes and gets no input.
*   The agent reads text files in UTF-8 of up to 10 MiB.
*   The agent can't stop a process that leaves the process group of its command.

## Contribute

To report a bug or suggest a change, [open an issue][issues]. To work on the code, see
[Contribute to Coding agent](CONTRIBUTING.md). To report a vulnerability, follow the
[security policy](SECURITY.md).

## License

This project is available under the [MIT License](LICENSE).

[ci]: https://github.com/thirathawat/coding-agent/actions/workflows/ci.yml
[ci-badge]: https://github.com/thirathawat/coding-agent/actions/workflows/ci.yml/badge.svg?branch=main
[claude]: https://platform.claude.com/docs
[compaction]: https://platform.claude.com/docs/en/build-with-claude/compaction
[console]: https://platform.claude.com/settings/keys
[issues]: https://github.com/thirathawat/coding-agent/issues
[license-badge]: https://img.shields.io/badge/license-MIT-blue.svg
[models]: https://platform.claude.com/docs/en/about-claude/models/overview
