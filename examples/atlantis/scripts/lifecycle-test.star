"""Exercise stale cleanup and approval boundaries without touching running services."""

load("atlantis.star", "current", "in_project", "review_once", "start", "stop")
load("atlantis.star", "robot_feedback")

directory = fs.mkdtemp() + "/"
defer(fs.remove, directory, recursive = True)
paths = [
    "project", "author", "reviewer", "robot", "network",
    "server.env", "revision", "digest", "seed",
]

def seed(value):
    """Stand in for startup by marking each disposable file with its run ID."""
    for path in paths:
        fs.write_file(directory + path, value)

def destroy(project):
    """Record which run teardown selected without calling Docker."""
    fs.write_file(directory + "destroyed-" + project, project)

# Pause cleanup after it sees the old ID, then replace the stack before it resumes.
start(directory, lambda: seed("old"))
paused = current(directory)
stop(directory, current(directory), destroy)
start(directory, lambda: seed("new"))
stop(directory, paused, destroy)
if fs.exists(directory + "destroyed-new") or any([fs.read_file(directory + path) != "new" for path in paths]):
    fail("Stale teardown affected the replacement stack")
stop(directory, current(directory), destroy)
if not fs.exists(directory + "destroyed-new") or any([fs.exists(directory + path) for path in paths]):
    fail("Normal teardown left stack files")

def unexpected():
    """Fail if a stale or repeated request reaches a remote side effect."""
    fail("Stale or repeated approval reached Gitea")

def replace_after_review():
    """Simulate another run taking over between review and apply."""
    # Inject a generation change at the boundary between review and comment.
    fs.remove(directory + "approval")
    fs.write_file(directory + "project", "successor", overwrite = True)

def exercise_approval(project):
    """Ensure a stale review cannot authorize work on the successor."""
    if review_once(directory, project, replace_after_review, unexpected) != None:
        fail("Stale approval was accepted")
    if fs.exists(directory + "approval") or current(directory) != "successor":
        fail("Stale approval affected the replacement")

def exercise_repeat(project):
    """Check that a successful approval consumes the only attempt."""
    result = review_once(directory, project, lambda: "review", lambda: "comment")
    if result != ("review", "comment"):
        fail("Fresh approval was refused")
    if review_once(directory, project, unexpected, unexpected) != None:
        fail("Approval was repeated")

start(directory, lambda: seed("first"))
in_project(directory, exercise_approval)
in_project(directory, exercise_repeat)
stop(directory, current(directory), destroy)
if fs.exists(directory + "approval"):
    fail("Teardown left an approval marker")

# A previous success must never satisfy the next request.
comments = [{"id": n, "user": {"login": "robot"}, "body": "Ran Apply " + str(n)} for n in [10, 21]]
if robot_feedback(comments, 20) != ["Ran Apply 21"]:
    fail("Only feedback newer than the apply request counts")
