# Exercise stale cleanup and approval boundaries without touching running services.

atlantis = module.load("../scripts/atlantis.star")
common = module.load("../scripts/common.star")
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

def destroy(project):
    # Record which run teardown selected without calling Docker.
    fs.write_file(directory + "destroyed-" + project, project)

# Pause cleanup after it sees the old ID, then replace the stack before it resumes.
atlantis.start(directory, lambda: seed("old"))
paused = common.current(directory)
atlantis.stop(directory, common.current(directory), destroy)

atlantis.start(directory, lambda: seed("new"))
atlantis.stop(directory, paused, destroy)
if (
    fs.exists(directory + "destroyed-new") or
    any([fs.read_file(directory + path) != "new" for path in paths])
):
    fail("Stale teardown affected the replacement stack")

atlantis.stop(directory, common.current(directory), destroy)
if (
    not fs.exists(directory + "destroyed-new") or
    any([fs.exists(directory + path) for path in paths])
):
    fail("Normal teardown left stack files")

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

atlantis.stop(directory, common.current(directory), destroy)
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
