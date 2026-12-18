# Generate the offline repository and verify separate automatic S3 backends.

atlantis = module.load("../scripts/atlantis.star")
directory = fs.mkdtemp() + "/"
defer(fs.remove, directory, recursive = True)

# Build the same repository that Gitea receives, without starting any services.
fixture = directory + "repository"
atlantis.prepare_repository(fixture)

# Check the generated stacks, since the shared template alone cannot prove
# that demo and QA resolve to separate buckets and keys.
for stage in ["demo", "qa"]:
    manifest = yaml.decode(fs.read_file(fixture + "/stacks/deploy/" + stage + ".yaml"))
    hello = manifest["components"]["terraform"]["hello"]
    backend = hello["backend"]["s3"]

    if hello["backend_type"] != "s3" or not hello["provision"]["backend"]["enabled"]:
        fail("Expected automatic S3 provisioning")
    if (
        backend["bucket"] != "atlantis-" + stage + "-state" or
        backend["key"] != stage + "/hello.tfstate"
    ):
        fail("State locations must be independent")
    if not backend["use_path_style"] or backend["endpoints"]["s3"] != "http://aws:4566":
        fail("State must stay in Floci")

# Shared files trigger both projects. A stack edit triggers only its own project.
config = yaml.decode(fs.read_file(fixture + "/atlantis.yaml"))
projects = {project["name"]: project for project in config["projects"]}
if sorted(projects.keys()) != ["demo-hello", "qa-hello"]:
    fail("Expected the demo and QA projects")

for stage in ["demo", "qa"]:
    autoplan = projects[stage + "-hello"]["autoplan"]
    expected = [
        "components/terraform/hello/**/*",
        "stacks/deploy/" + stage + ".yaml",
    ]

    if not autoplan["enabled"] or sorted(autoplan["when_modified"]) != sorted(expected):
        fail("Unexpected autoplan dependencies for " + stage)

# Gitea must receive exactly what the generator wrote.
original = fs.read_file(fixture + "/atlantis.yaml")
atlantis.generate(fixture)
if original != fs.read_file(fixture + "/atlantis.yaml") or original.strip().startswith("{"):
    fail("Expected unchanged generated YAML")

if sorted(config["workflows"].keys()) != ["atmos"]:
    fail("Expected a single shared Atmos workflow")
for project in config["projects"]:
    if project["workflow"] != "atmos":
        fail("Expected both projects to use the Atmos workflow")

for action in ["plan", "apply"]:
    if config["workflows"]["atmos"][action]["steps"] != [{"run": "atmos terraform " + action}]:
        fail("Expected a native Atmos " + action + " step")
