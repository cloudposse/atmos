# Compare isolated Git revisions using the real plugin and Atmos affected command.
def git(root, *args):
    return exec.run(["git"] + list(args), working_directory=root, output="capture").stdout.strip()


def commit(root, message):
    git(root, "add", ".")
    git(root, "-c", "commit.gpgsign=false", "commit", "-m", message)


def check_change(root, path, expected):
    base = git(root, "rev-parse", "HEAD")
    fs.write_file(root + "/" + path, "changed\n", overwrite=True)
    commit(root, "change " + path)
    result = atmos.run(["describe", "affected", "--base", base, "--format=json"], working_directory=root, output="capture")
    rows = json.decode(result.stdout)
    addresses = [(row["stack"], row["component"], row["affected"]) for row in rows]
    if addresses != expected:
        fail("Change to %s: expected %s, got %s" % (path, expected, rows))


def expect_failure(root, args, fragments):
    result = atmos.run(args, working_directory=root, output="capture", check=False)
    output = result.stdout + result.stderr
    if result.exit_code == 0:
        fail("%s unexpectedly succeeded" % args)
    for fragment in fragments:
        if fragment not in output:
            fail("%s omitted %s: %s" % (args, fragment, output))


def check_inventory_diagnostics(root):
    fs.write_file(root + "/stacks/reader.yaml", """name: reader
components:
  terraform:
    policies:
      vars:
        saved: !terraform.state vpc production .id
""")
    expect_failure(root, ["describe", "component", "policies", "-s", "reader", "--format=json"], [
        "Terramate components support inventory only",
        "during resolve state",
        "Use your Terramate workflow",
    ])
    fs.mkdir(root + "/other/vpc", parents=True)
    fs.write_file(root + "/other/vpc/stack.tm.hcl", "stack {}\n")
    fs.write_file(root + "/stacks/production.yaml", json.encode({
        "name": "production",
        "import": ["terramate://live/vpc", "terramate://other/vpc"],
    }), overwrite=True)
    expect_failure(root, ["validate", "stacks"], [
        "live/vpc", "other/vpc", 'both become component "vpc"', "Import the units into separate Atmos stacks",
    ])


def main():
    root = fs.mkdtemp(prefix="atmos-terramate-watch-")
    defer(fs.remove, root, recursive=True)
    git(root, "init", "-b", "main")
    git(root, "config", "user.name", "Atmos fixture")
    git(root, "config", "user.email", "fixture@example.invalid")
    git(root, "remote", "add", "origin", "https://github.com/example/fixture.git")  # Local comparisons only.
    for directory in ["live/vpc", "stacks", "shared", "components/terraform/policies"]:
        fs.mkdir(root + "/" + directory, parents=True)
    fs.write_file(root + "/atmos.yaml", json.encode({
        "base_path": ".",
        "plugins": {"packages": {"terramate": {"path": fs.resolve(".")}}},
        "components": {"terraform": {"base_path": "components/terraform", "terramate": {"enabled": True}}},
        "stacks": {"base_path": "stacks", "included_paths": ["*.yaml"]},
    }))
    fs.write_file(root + "/components/terraform/policies/main.tf", "terraform {}\n")
    fs.write_file(root + "/live/vpc/stack.tm.hcl", 'stack { watch = ["/shared/env[1].yaml"] }\n')
    fs.write_file(root + "/stacks/production.yaml", json.encode({
        "name": "production",
        "import": ["terramate://live/vpc"],
        "components": {"terraform": {"policies": {"dependencies": {"files": ["shared/policy-*.json"]}}}},
    }))
    for name in ["env[1].yaml", "env1.yaml", "policy-network.json"]:
        fs.write_file(root + "/shared/" + name, "initial\n")
    commit(root, "declare a literal Terramate watch and an Atmos glob")

    check_change(root, "shared/env[1].yaml", [("production", "vpc", "file")])
    check_change(root, "shared/env1.yaml", [])
    check_change(root, "shared/policy-network.json", [("production", "policies", "file")])
    check_inventory_diagnostics(root)


main()
