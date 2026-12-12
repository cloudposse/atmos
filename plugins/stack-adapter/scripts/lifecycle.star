# Exercise both engines when available. The fixture has only local modules and outputs.
def run(root, args):
    return atmos.run(args, working_directory=root, env={"TF_IN_AUTOMATION": "true"}, output="capture").stdout

def lifecycle(package, binary):
    root = fs.mkdtemp(prefix="atmos-stack-adapter-")
    defer(fs.remove, root, recursive=True)
    fs.mkdir(root + "/stacks", parents=True)
    for rel in ["main.tfcomponent.hcl", "deploy.tfdeploy.hcl", "modules/network/main.tf", "modules/app/main.tf"]:
        target = root + "/payments/" + rel
        fs.mkdir(target.rsplit("/", 1)[0], parents=True)
        fs.write_file(target, fs.read_file(package + "/fixtures/payments/" + rel))
    fs.write_file(root + "/stacks/production.yaml", """name: production
import:
  - path: tfdeploy://payments
    deployment: prod
components:
  terraform:
    network: {metadata: {terraform_workspace: producer}}
    app: {metadata: {terraform_workspace: consumer}}
""")
    fs.write_file(root + "/stacks/sandbox.yaml", """name: sandbox
vars: {cidr: inherited-range}
import: [tfcomponent://payments]
""")
    fs.write_file(root + "/atmos.yaml", json.encode({
        "base_path": ".",
        "components": {"terraform": {
            "base_path": "components/terraform",
            "command": binary,
            "tfdeploy": {"enabled": True, "discovery": {"enabled": True}, "managed_stacks": {"production": "state"}},
            "tfcomponent": {"enabled": True},
        }},
        "stacks": {"base_path": "stacks", "included_paths": ["*.yaml", "*.atmos.hcl"]},
        "plugins": {"packages": {"stack-adapter": {"path": package}}},
    }))
    rows = json.decode(run(root, ["list", "instances", "--format=json"]))
    if sorted([r["Stack"] + "/" + r["Component"] for r in rows]) != [
        "dev/app", "dev/network", "production/app", "production/network", "sandbox/app", "sandbox/network",
    ]:
        fail("unexpected discovery and import inventory: " + str(rows))
    vars = json.decode(run(root, ["describe", "component", "network", "-s", "sandbox", "--format=json"]))["vars"]
    if vars != {"cidr": "inherited-range"}:
        fail("unexpected inherited inputs: " + str(vars))
    denied = atmos.run(["terraform", "plan", "network", "-s", "dev"], working_directory=root, output="capture", check=False)
    if denied.exit_code == 0 or "state destination" not in denied.stdout + denied.stderr:
        fail("unowned deployment: " + str(denied.exit_code) + " " + denied.stdout + denied.stderr)
    run(root, ["terraform", "apply", "--all", "-s", "production", "--", "-auto-approve"])
    file = root + "/state/production/app/workspaces/consumer/terraform.tfstate"
    if json.decode(fs.read_file(file))["outputs"]["received"]["value"] != "10.20.0.0/16":
        fail("consumer did not read the imported producer's output")
    fs.write_file(root + "/stacks/reader.yaml", """name: reader
components:
  terraform:
    consumer:
      vars:
        state_value: !terraform.state network production .cidr
        output_value: !terraform.output network production cidr
""")
    lookup = json.decode(run(root, ["describe", "component", "consumer", "-s", "reader", "--format=json"]))["vars"]
    if lookup != {"state_value": "10.20.0.0/16", "output_value": "10.20.0.0/16"}:
        fail("YAML consumers resolved incorrect state: " + str(lookup))
    # An overridden call in an imported catalog must never read the missing component.
    fs.mkdir(root + "/stacks/catalog", parents=True)
    fs.write_file(root + "/stacks/catalog/reader.atmos.hcl", """components {
  terraform {
    component "consumer" {
      vars { state_value = atmos::terraform::state("missing", "production", ".cidr") }
    }
  }
}
""")
    fs.write_file(root + "/stacks/hcl-reader.atmos.hcl", """stack "hcl-reader" {
  import = ["catalog/reader.atmos.hcl"]
  components {
    terraform {
      component "consumer" {
        vars {
          state_value = atmos::terraform::state("network", "production", ".cidr")
          output_value = atmos::terraform::output("network", "production", "cidr")
        }
      }
    }
  }
}
""")
    result = atmos.run(["describe", "component", "consumer", "-s", "hcl-reader", "--format=json"], working_directory=root, output="capture", check=False)
    if result.exit_code:
        fail("HCL reader failed: " + result.stderr + result.stdout)
    hcl_lookup = json.decode(result.stdout)["vars"]
    if hcl_lookup != lookup:
        fail("HCL and YAML consumers resolved different state: " + str(hcl_lookup))
    run(root, ["terraform", "plan", "--all", "-s", "production", "--", "-detailed-exitcode"])
    run(root, ["terraform", "destroy", "--all", "-s", "production", "--", "-auto-approve"])

    if json.decode(fs.read_file(file))["resources"]:
        fail("destroy left resources in app state")

    uri = "tfcomponent://payments/modules/network"
    fs.write_file(root + "/stacks/empty.yaml", json.encode({"name": "empty", "import": [uri]}))
    empty = atmos.run(["validate", "stacks"], working_directory=root, output="capture", check=False)
    diagnostic = empty.stdout + empty.stderr
    if empty.exit_code == 0 or uri not in diagnostic or "tfcomponent provider" not in diagnostic or "terragrunt.hcl" in diagnostic:
        fail("unexpected empty catalog diagnostic: " + diagnostic)

def main():
    engines = [engine for engine in ["terraform", "tofu"] if exec.which(engine)]
    if not engines:
        fail("install Terraform or OpenTofu to run lifecycle tests")
    for engine in engines:
        lifecycle(fs.resolve("."), exec.which(engine))

main()
