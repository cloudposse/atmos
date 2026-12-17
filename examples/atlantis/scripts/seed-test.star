"""Generate the offline repository and verify separate automatic S3 backends."""

load("atlantis.star", "prepare_repository")
directory = fs.mkdtemp() + "/"
defer(fs.remove, directory, recursive = True)

# Build the same repository that Gitea receives, without starting any services.
fixture = directory + "repository"
prepare_repository(fixture)

# Check the generated stacks, since the shared template alone cannot prove
# that demo and QA resolve to separate buckets and keys.
for stage in ["demo", "qa"]:
    manifest = yaml.decode(fs.read_file(fixture + "/stacks/deploy/" + stage + ".yaml"))
    hello = manifest["components"]["terraform"]["hello"]
    backend = hello["backend"]["s3"]
    if hello["backend_type"] != "s3" or not hello["provision"]["backend"]["enabled"]:
        fail("Expected automatic S3 provisioning")
    if backend["bucket"] != "atlantis-" + stage + "-state" or backend["key"] != stage + "/hello.tfstate":
        fail("State locations must be independent")
    if not backend["use_path_style"] or backend["endpoints"]["s3"] != "http://aws:4566":
        fail("State must stay in Floci")
