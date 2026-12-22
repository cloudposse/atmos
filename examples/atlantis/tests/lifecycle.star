# Exercise stale cleanup and approval boundaries without touching running services.

atlantis = module.load("../scripts/atlantis.star")
common = module.load("../scripts/common.star")
docker = module.load("../scripts/docker.star")
gitea = module.load("../scripts/gitea.star")

directory = fs.mkdtemp() + "/"
defer(fs.remove, directory, recursive = True)
paths = [
    "project", "author", "reviewer", "atlantis",
    "server.env", "revision", "digest", "seed",
]

def seed(value):
    # Stand in for startup by marking each disposable file with its run ID.
    for path in paths:
        fs.write_file(directory + path, value)

# Select the Docker engine architecture independently of the host OS.
for platform, arch in [
    ("linux/amd64", "amd64"),
    ("linux/x86_64", "amd64"),
    ("linux/arm64", "arm64"),
    ("linux/aarch64", "arm64"),
    ("darwin/arm64", None),
    ("linux/386", None),
]:
    if docker.linux_arch(platform) != arch:
        fail("Unexpected build target for " + platform)

# Development builds use only the local binary and the Atlantis base image.
dev_recipe = fs.read_file("image/Dockerfile.dev")
if "ghcr.io/cloudposse/atmos" in dev_recipe:
    fail("Development builds must be independent of the Atmos release image")
if "COPY --chmod=0755 atmos /usr/local/bin/atmos" not in dev_recipe.splitlines():
    fail("The Atlantis user must be able to execute the local binary even with umask 077")
if "COPY --chmod=0644 repos.yaml /repos.yaml" not in dev_recipe.splitlines():
    fail("The Atlantis user must be able to read the demo policy even with umask 077")

release_recipe = fs.read_file("image/Dockerfile")
if "FROM ghcr.io/cloudposse/atmos:1.236.0 AS atmos" not in release_recipe:
    fail("Expected the stable Atmos release tag")

docker.check_release_build(0)
destroyed = []

def destroy(project):
    # Record which run teardown selected without calling Docker.
    destroyed.append(project)
    fs.write_file(directory + "destroyed-" + project, project)

# Ordinary shutdown retains the reviewed plan and the consumed approval.
def suspend(project):
    fs.write_file(directory + "stopped", project)

atlantis.start(directory, lambda: seed("saved"))
if docker.runner_image(directory, "saved") != "atmos-atlantis:local":
    fail("Default mode selected a development image")

fs.write_file(directory + "dev", "saved")
docker.check_mode(directory, "saved", True)
if docker.runner_image(directory, "saved") != "atmos-atlantis:dev":
    fail("Development mode selected a release image")

fs.write_file(directory + "ready", "saved")
fs.write_file(directory + "approval", "saved")
atlantis.stop(directory, "saved", suspend)

if (
    fs.read_file(directory + "stopped") != "saved" or
    any([fs.read_file(directory + path) != "saved" for path in paths + ["ready", "approval"]])
):
    fail("Stopping the demo lost the saved run")

# up --reset must discard the old run exactly once before creating a new one.
atlantis.start(directory, lambda: seed("fresh"), destroy)
if (
    destroyed != ["saved"] or fs.exists(directory + "dev") or
    not fs.exists(directory + "destroyed-saved") or
    common.current(directory) != "fresh" or
    fs.exists(directory + "approval") or fs.exists(directory + "ready")
):
    fail("Fresh startup reused saved state")

atlantis.reset_project(directory, "fresh", destroy)
atlantis.reset_project(directory, common.current(directory), destroy)
atlantis.reset_project(directory, common.current(directory), destroy)
if destroyed != ["saved", "fresh"] or common.current(directory) != None:
    fail("Empty reset invoked destruction or retained a project")

# Pause cleanup after it sees the old ID, then replace the stack before it resumes.
atlantis.start(directory, lambda: seed("old"))
paused = common.current(directory)
atlantis.reset_project(directory, common.current(directory), destroy)

atlantis.start(directory, lambda: seed("new"))
atlantis.reset_project(directory, paused, destroy)
if (
    fs.exists(directory + "destroyed-new") or
    any([fs.read_file(directory + path) != "new" for path in paths])
):
    fail("Stale teardown affected the replacement stack")

atlantis.reset_project(directory, common.current(directory), destroy)
if (
    not fs.exists(directory + "destroyed-new") or
    any([fs.exists(directory + path) for path in paths])
):
    fail("Reset left stack files")

def unexpected():
    # Fail if a stale or repeated request reaches a remote side effect.
    fail("Stale or repeated approval reached Gitea")

def replace_after_review():
    # Simulate another run taking over between review and apply.
    # Inject a generation change at the boundary between review and comment.
    fs.remove(directory + "approval")
    fs.write_file(directory + "project", "successor", overwrite = True)

def exercise_approval(project):
    # Ensure a stale review cannot authorize work on the successor.
    if atlantis.review_once(directory, project, replace_after_review, unexpected) != None:
        fail("Stale approval was accepted")
    if fs.exists(directory + "approval") or common.current(directory) != "successor":
        fail("Stale approval affected the replacement")

def exercise_repeat(project):
    # Check that a successful approval consumes the only attempt.
    result = atlantis.review_once(directory, project, lambda: "review", lambda: "comment")
    if result != ("review", "comment"):
        fail("Fresh approval was refused")
    if atlantis.review_once(directory, project, unexpected, unexpected) != None:
        fail("Approval was repeated")

atlantis.start(directory, lambda: seed("first"))
atlantis.in_project(directory, exercise_approval)
atlantis.in_project(directory, exercise_repeat)

atlantis.reset_project(directory, common.current(directory), destroy)
if fs.exists(directory + "approval"):
    fail("Teardown left an approval marker")

# Only the active account can report a result for the current request.
comments = [
    {"id": 10, "user": {"login": "atlantis"}, "body": "Old result"},
    {"id": 21, "user": {"login": "atlantis"}, "body": "Ran Apply"},
    {"id": 22, "user": {"login": "robot"}, "body": "Legacy result"},
]
if gitea.bot_feedback(comments, 20, gitea.bot_login(directory)) != ["Ran Apply"]:
    fail("Expected fresh feedback from Atlantis only")

fs.write_file(directory + "robot", "legacy")
if gitea.bot_feedback(comments, 20, gitea.bot_login(directory)) != ["Legacy result"]:
    fail("Existing stacks must keep their original account")
fs.remove(directory + "robot")

# Startup is complete only when the last check for this run succeeded.
if atlantis.startup_complete(directory, "first"):
    fail("An interrupted startup was reported ready")

fs.write_file(directory + "ready", "first")
if (
    not atlantis.startup_complete(directory, "first") or
    atlantis.startup_complete(directory, "second")
):
    fail("Readiness must belong to the current run")

if not atlantis.approval_refused(1, "", "Approval already attempted. Start over."):
    fail("A late contender should see the consumed approval")
if (
    atlantis.approval_refused(1, "", "network error") or
    atlantis.approval_refused(1, "Applied plan", "Approval already attempted")
):
    fail("Unexpected approval results must not count as refusals")

# A retry must finish a partial review and reuse a completed one.
review_dir = fs.mkdtemp() + "/"
defer(fs.remove, review_dir, recursive = True)
fs.write_file(review_dir + "digest", "saved")
atlantis.save_review(review_dir, "head", "saved")
atlantis.save_review(review_dir, "head", "saved")
if fs.read_file(review_dir + "revision") != "head" or fs.read_file(review_dir + "digest") != "saved":
    fail("Validation did not preserve the saved review")
