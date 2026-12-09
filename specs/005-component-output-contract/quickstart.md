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
        image: !output app-image image
        image_digest: !output app-image digest
```
Order the runs with a workflow:
```bash
atmos container build app-image -s prod
atmos terraform apply app -s prod
```

## Show the value while describing
```bash
atmos describe component app -s prod                    # placeholder, no external call
atmos describe component app -s prod --resolve-outputs  # live read
```

## Check the contract
1. A read of an unknown key fails and lists the published keys.
2. A read before the first build fails and names the component.
3. Two components named `app` of different types in one stack fail validation.
4. `describe affected` lists `app` after a change to `app-image` because of the declared dependency.
