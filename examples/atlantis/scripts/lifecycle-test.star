load("modules/lifecycle.star", "current", "start", "stop")

directory = fs.mkdtemp(dir = "../../.context") + "/"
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
