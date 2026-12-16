load("../cast_checks.star", "load_text", "strip_ansi", "assert_no_local_paths", "assert_no_experimental", "assert_no_error_output", "assert_colored")

text = load_text("../../website/static/casts/examples/starlark-stacks/factory.cast")
assert_no_local_paths(text)
assert_no_experimental(text)
assert_no_error_output(text)
plain = strip_ansi(text).replace("\r", "")
for marker in ["AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY_ID", "PRIVATE KEY", "ghp_", "github_pat_"]:
    if marker in plain:
        fail("unexpected credential marker: " + marker)
for path in ["stacks/catalog/apps.star", "stacks/deploy/dev.atmos.star"]:
    if fs.read_file("../../examples/starlark-stacks/" + path).strip() not in plain:
        fail("cast does not match " + path)
assert_colored(text, "Component")
assert_colored(text, "deploy terraform/dev/shop")
assert_colored(text, "destroy terraform/dev/admin")

def result(command):
    marker = "> " + command + "\n"
    if plain.count(marker) != 1:
        fail("expected one invocation of " + command)
    return plain.split(marker)[1].split("\n> ")[0].strip()

table = result("atmos list instances")
if not regex.search(r"Component +Stack +Type +Engine", table):
    fail("expected the native instance table")
exported = yaml.decode(result("atmos stack export -s dev"))
if exported["name"] != "dev":
    fail("wrong exported stack")
up = result("./storefront up dev")
down = result("./storefront down dev")
if plain.index("./storefront up dev") >= plain.index("./storefront down dev"):
    fail("expected up before down")
for name, replicas in {"admin": 1, "shop": 2}.items():
    for stack in ["dev", "prod"]:
        if not regex.search(name + " +" + stack + " +terraform +terraform", table):
            fail("missing table row for " + stack + "/" + name)
    instance = exported["components"]["terraform"][name]
    if instance["metadata"]["component"] != "site" or instance["vars"]["replicas"] != replicas:
        fail("unexpected exported instance " + name)
    output = "atmos terraform output " + name + " -s dev"
    before = plain.index(output + "\n")
    after = plain.index(output + " -json")
    removal = plain.index("./storefront down dev")
    if before <= plain.index("./storefront up dev") or before >= removal or after <= removal:
        fail("expected output checks before and after teardown for " + name)
    expected = "replicas = " + str(replicas)
    if "deploy terraform/dev/" + name + ": succeeded" not in up or not result(output).endswith(expected):
        fail("missing applied output for " + name)
    if "destroy terraform/dev/" + name + ": succeeded" not in down or expected + " -> null" not in down:
        fail("missing removal for " + name)
    if not result(output + " -json").endswith("{}"):
        fail("expected empty outputs after destroying " + name)
ui.success("Starlark stack recording validated")
