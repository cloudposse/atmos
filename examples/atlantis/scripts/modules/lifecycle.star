# Keep the lock outside the files removed by teardown. Snapshot the project
# before waiting so an old down cannot follow a new up into the next run.
def current(directory):
    marker = directory + "project"
    return fs.read_file(marker) if fs.exists(marker) else None

def start(directory, create):
    fs.lock(directory + "lifecycle.lock", _start, args = [directory, create])

def _start(directory, create):
    if current(directory) != None:
        fail("Run atmos lab down before starting another lab")
    create()

# Keep validation and approval on one generation, including the wait for
# feedback. A second approval must not queue behind an in-flight apply.
def in_project(directory, action, args = []):
    project = current(directory)
    fs.lock(directory + "lifecycle.lock", _run, args = [directory, project, action, args])

def _run(directory, project, action, args):
    if not project or current(directory) != project:
        fail("Lab changed or stopped. Start over.")
    action(project, *args)

def review_once(directory, project, review, apply):
    # Reserve before the first remote write. If the response is lost, never
    # retry an ambiguous apply against the same disposable PR.
    if current(directory) != project or fs.exists(directory + "approval"):
        return None
    fs.write_file(directory + "approval", project)
    result = review()
    if current(directory) != project:
        return None
    return (result, apply())

def stop(directory, expected, destroy):
    if expected != None:
        fs.lock(directory + "lifecycle.lock", _stop, args = [directory, expected, destroy], wait = True, timeout = "2m")

def _stop(directory, expected, destroy):
    if current(directory) != expected:
        return
    destroy(expected)
    for path in ["seed", "state", "author", "reviewer", "robot", "revision", "digest", "approval", "project"]:
        if fs.exists(directory + path):
            fs.remove(directory + path, recursive = True)
