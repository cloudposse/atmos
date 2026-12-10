# Quickstart: Component Output Contract

## Chain a container build into Terraform
```yaml
components:
  container:
    app-image:
      vars: { context: ./app }
  terraform:
    app:
      dependencies:
        components:
          - component: app-image      # optional: only for describe affected
            kind: container
      vars:
        image: !stack.output app-image image
        image_digest: !stack.output app-image digest
```
Order the runs with a workflow:
```bash
atmos container build app-image -s prod
atmos terraform apply app -s prod
```

## Show the value while describing
```bash
atmos describe component app -s prod                        # live read
atmos describe component app -s prod --skip=stack.output   # call text, no external call
```

## Check the contract
1. A read of an unknown key fails and lists the published keys.
2. A read before the first build fails and names the component.
3. Two components named `app` of different types in one stack fail validation.
4. `describe affected` lists `app` after a change to `app-image` because of the declared dependency.

## Step 5: a name shared across types fails

Define `app` as a container component and as a Terraform component in one stack, then run any command. The command fails with an error that names the stack, the name and both types, and says to rename one component (FR-016).

## Step 6: an unknown dependency kind fails

Declare `dependencies.components` with `kind: nope`. The command fails when the stack loads, and the error lists the supported kinds (FR-009a).

