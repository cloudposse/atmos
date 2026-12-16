load("modules/gitea.star", "compose", "root")

project = fs.read_file(root + "project")
other = "65534"
control = "/tmp/foreign-state-" + project
admin = ["exec", "-T", "--user", "0", "atlantis"]
compose(admin + ["mkdir", "-m", "700", control])
defer(compose, admin + ["rmdir", control])
compose(admin + ["chown", other, control])

def denied(user, path):
    args = ["docker", "compose", "-f", "compose.yaml", "-p", project, "exec", "-T", "--user", user, "atlantis", "ls", path]
    result = exec.run(args, output = "capture", check = False)
    if result.exit_code == 0 or "Permission denied" not in result.stderr:
        fail("Expected a Linux permission denial for " + path)

uid = compose(["exec", "-T", "atlantis", "id", "-u"])
denied(uid, control)
denied(other, "/state")
print("Linux mode 0700 denied UID " + uid + " on foreign state and UID " + other + " on Atlantis state")
