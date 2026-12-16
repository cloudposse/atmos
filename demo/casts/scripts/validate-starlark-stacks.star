load("../cast_checks.star", "load_text", "strip_ansi", "assert_no_local_paths", "assert_no_experimental", "assert_no_error_output")

text = load_text("../../website/static/casts/examples/starlark-stacks/factory.cast")
assert_no_local_paths(text)
assert_no_experimental(text)
assert_no_error_output(text)
plain = strip_ansi(text).replace("\r", "")
for marker in ["AWS_SECRET_ACCESS_KEY", "AWS_ACCESS_KEY_ID", "PRIVATE KEY", "ghp_", "github_pat_"]:
    if marker in plain:
        fail("unexpected credential marker: " + marker)
for path in ["stacks/catalog/apps.star", "stacks/deploy/prod.atmos.star"]:
    if fs.read_file("../../examples/starlark-stacks/" + path).strip() not in plain:
        fail("cast does not match " + path)
for needle in ["atmos list instances -f csv", "admin,dev,terraform", "admin,prod,terraform", "shop,dev,terraform", "shop,prod,terraform", "atmos stack export -s prod"]:
    if needle not in plain:
        fail("cast is missing " + needle)
exported = yaml.decode(plain.split("atmos stack export -s prod")[-1].strip().rstrip(">").strip())
if exported["name"] != "prod":
    fail("wrong exported stack")
for name, replicas in {"admin": 1, "shop": 4}.items():
    instance = exported["components"]["terraform"][name]
    if instance["metadata"]["component"] != "site" or instance["vars"]["replicas"] != replicas:
        fail("unexpected exported instance " + name)
ui.success("Starlark stack recording validated")
