# Run these checks explicitly against a live demo. Floci has no host port.
atlantis = module.load("../scripts/atlantis.star")
common = module.load("../scripts/common.star")
docker = module.load("../scripts/docker.star")
gitea = module.load("../scripts/gitea.star")

def read_state(project, phase):
    # Keep the signed requests and the raw Terraform state inside Atlantis.
    _, services = docker.inspect_stack(project, require_browser = True)
    version = json.decode(docker.server(["/usr/local/bin/atmos", "version", "--format", "json"]))
    if version["version"].lstrip("v") == "1.235.1":
        fail("The demo image lacks signed S3 reads. This test needs a private test image with s3_read.")

    result = common.run(
        [
            "docker", "exec", "-i", services["atlantis"],
            "/usr/local/bin/atmos", "--interpreter=starlark", "-", phase,
        ],
        fs.read_file("tests/floci-read.star"),
        title = "Checking demo and QA in Floci",
    )

    if phase == "applied":
        if not regex.search("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", result):
            fail("Missing verified state lineage")
    elif result != "verified":
        fail("Missing Floci verification result")
    return result

def check(project, phase):
    before = read_state(project, phase)
    if phase != "applied":
        return

    # Another PR command must plan against the existing object, without applying again.
    request_id = gitea.request(
        common.repo + "/issues/1/comments", "reviewer", {"body": "atlantis plan -p demo-hello"},
        title = "Requesting a second plan against the saved state",
    )["id"]

    body = gitea.feedback("Ran Plan", after = request_id)
    if "No changes" not in body and "no changes" not in body:
        fail("The second plan did not reuse the reviewed state")

    if read_state(project, phase) != before:
        fail("The second plan replaced the state")

phase = ctx.flags["phase"]
if phase not in ["empty", "planned", "applied"]:
    fail("Use --phase empty, planned or applied")

atlantis.in_project(common.root, check, [phase])
