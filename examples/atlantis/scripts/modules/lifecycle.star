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

def stop(directory, expected, destroy):
    if expected != None:
        fs.lock(directory + "lifecycle.lock", _stop, args = [directory, expected, destroy], wait = True, timeout = "2m")

def _stop(directory, expected, destroy):
    if current(directory) != expected:
        return
    destroy(expected)
    for path in ["seed", "state", "author", "reviewer", "robot", "revision", "digest", "project"]:
        if fs.exists(directory + path):
            fs.remove(directory + path, recursive = True)
