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

# A replan can replace PLANFILE at any time. Only a verified snapshot may reach apply.
workflows = yaml.decode(fs.read_file(fixture + "/atlantis.yaml"))["workflows"]
steps_for_apply = workflows["demo-hello"]["apply"]["steps"]
if len(steps_for_apply) != 1:
    fail("Expected one guarded demo apply")
command = steps_for_apply[0]["run"]

if (
    not command.startswith("set -eu") or
    not command.strip().endswith('atmos terraform apply hello -s demo --planfile "$snapshot"')
):
    fail("Apply must consume the checked snapshot")
if 'rmdir "/tmp/approved-$revision-${digest%% *}"' not in command:
    fail("Missing one-use approval for the saved plan")
