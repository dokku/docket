# Documentation

Complete documentation for docket, a declarative way to pre-package and ship applications on Dokku.

## Getting started

- [Getting started](getting-started.md) -- why docket, installation, and your first recipe

## Reference

- [Command reference](command-reference.md) -- every command and flag
- [Tasks](tasks/README.md) -- reference for every task type
- [Task catalog](task-catalog.md) -- the `docket schema` document, the same reference for tooling

## Guides

- [Recipes](recipes.md) -- the recipe file format, plays, and multi-app recipes
- [HCL recipes](hcl.md) -- writing a recipe in HCL, block by block
- [Inputs](inputs.md) -- parameterize a recipe with variables and `--vars-file`
- [Task envelope](task-envelope.md) -- tags, conditionals, loops, and error handling per task
- [Remote execution](remote-execution.md) -- drive a remote Dokku server over SSH
- [Migration](migration.md) -- move a Dokku setup to a new server
- [JSON output](json-output.md) -- the `--json` event schema for `apply` and `plan`
- [Wrapping docket from ansible-dokku](ansible-dokku.md) -- the contract for driving docket from another tool
- [Embedding docket in Go](embedding.md) -- the `sdk` package: reading a server back, reading one resource, building tasks, running them concurrently, faking dokku in tests, and its stability promise
- [Writing tasks](writing-tasks.md) -- contribute a new task type
- [Roadmap](roadmap.md) -- ideas for where docket could go next

## Comparisons

- [Comparisons](comparisons/README.md) -- how docket's plan/apply and idempotency compare to Terraform/OpenTofu, Ansible, Kubernetes, and other tools
