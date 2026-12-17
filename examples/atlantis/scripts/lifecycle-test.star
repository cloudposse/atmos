load("modules/lifecycle.star", "current", "in_project", "review_once", "start", "stop")
load("modules/lab.star", "robot_feedback")

directory = fs.mkdtemp() + "/"
defer(fs.remove, directory, recursive = True)
paths = ["project", "author", "reviewer", "robot", "state", "revision", "digest", "seed"]

def seed(value):
    for path in paths:
        fs.write_file(directory + path, value)

def destroy(project):
    fs.write_file(directory + "destroyed-" + project, project)

start(directory, lambda: seed("old"))
paused = current(directory)
stop(directory, current(directory), destroy)
start(directory, lambda: seed("new"))
stop(directory, paused, destroy)
if fs.exists(directory + "destroyed-new") or any([fs.read_file(directory + path) != "new" for path in paths]):
    fail("Stale teardown affected the replacement lab")
stop(directory, current(directory), destroy)
if not fs.exists(directory + "destroyed-new") or any([fs.exists(directory + path) for path in paths]):
    fail("Normal teardown left lab files")

def unexpected():
    fail("Stale or repeated approval reached Gitea")

def replace_after_review():
    # Inject a generation change at the boundary between review and comment.
    fs.remove(directory + "approval")
    fs.write_file(directory + "project", "successor", overwrite = True)

def exercise_approval(project):
    if review_once(directory, project, replace_after_review, unexpected) != None:
        fail("Stale approval was accepted")
    if fs.exists(directory + "approval") or current(directory) != "successor":
        fail("Stale approval affected the replacement")

def exercise_repeat(project):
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

comments = [{"id": n, "user": {"login": "robot"}, "body": "Ran Apply " + str(n)} for n in [10, 21]]
if robot_feedback(comments, 20) != ["Ran Apply 21"]:
    fail("Only feedback newer than the apply request counts")
