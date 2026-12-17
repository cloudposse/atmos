load("gitea.star", "account", "compose", "repo", "request", "root", "run", "seed", "stack")
load("lifecycle.star", "current", "in_project", "review_once", "start", "stop")

recording = "../../.context/atlantis-recording/"

def report(action, lines):
    # Keep only the same safe summary printed to the reader. Never capture raw API responses.
    text = "\n".join(lines)
    print(text)
    if os.getenv("ATLANTIS_RECORD", "") == "true":
        fs.mkdir(recording, parents = True)
        if action == "up":
            for old in ["up", "validate", "approve", "down"]:
                if fs.exists(recording + old):
                    fs.remove(recording + old)
        fs.write_file(recording + action, text + "\n")

def resources(project):
    label = "label=com.docker.compose.project=" + project
    return {kind: run(["docker", kind, "ls", "-q", "--filter", label] + (["-a"] if kind == "container" else [])).splitlines() for kind in ["container", "network", "volume"]}

def setup():
    if fs.exists(root + "project"):
        fail("Run atmos lab down before setup")
    if not fs.exists(root):
        fs.mkdir(root, parents = True)
    run(["docker", "compose", "-f", "compose.yaml", "pull"])
    arch = run(["docker", "version", "--format", "{{.Server.Arch}}"])
    run(["go", "build", "-p", "3", "-o", fs.resolve(root + "atmos"), "."], env = {"GOOS":"linux", "GOARCH":arch, "CGO_ENABLED":"0"}, directory = "../..")

def generate(directory):
    run(["atmos", "atlantis", "generate", "repo-config"], directory = directory)
    config = yaml.decode(fs.read_file(directory + "/atlantis.yaml"))
    if sorted([p["name"] for p in config["projects"]]) != ["demo-hello", "qa-hello"]:
        fail("Expected both projects")

def git(args):
    run(["git"] + args, env = {"GIT_CONFIG_GLOBAL":"/dev/null", "GIT_CONFIG_NOSYSTEM":"1"}, directory = seed)

def encode(value):
    return run(["base64"], value).replace("\n", "")

def up():
    if not fs.exists(root + "atmos"):
        fail("Run atmos lab setup")
    start(root, _up)

def _up():
    project = "hello" + run(["openssl", "rand", "-hex", "8"])
    if any(resources(project).values()):
        fail("Docker project already exists")
    fs.write_file(root + "project", project)
    compose(["up", "-d", "--pull", "never", "gitea"])
    compose(["exec", "-T", "gitea", "curl", "-q", "-fsS", "--retry", "20", "--retry-connrefused", "--retry-delay", "1", "http://gitea:3000/api/v1/version"])
    for user in ["author", "reviewer", "robot"]:
        account(user)
    request("/user/repos", "author", {"name":"hello", "auto_init":True, "default_branch":"main"})
    for user in ["reviewer", "robot"]:
        request(repo + "/collaborators/" + user, "author", {"permission":"write"}, "PUT")
    fs.mkdir(seed)
    git(["init", "-q"])
    run(["cp", "-R", "components", "stacks", "atmos.yaml", seed])
    for name in ["demo", "qa"]:
        path = seed + "/stacks/deploy/" + name + ".yaml"
        fs.write_file(path, fs.read_file(path).replace("path: " + name, "path: /state/" + name), overwrite = True)
    generate(seed)
    files = [{"operation":"create", "path":p, "content":encode(fs.read_file(seed + "/" + p))} for p in ["atmos.yaml", "atlantis.yaml", stack, "stacks/deploy/qa.yaml", "components/terraform/hello/main.tf"]]
    request(repo + "/contents", "author", {"files":files, "message":"Seed both stacks"})
    secret = run(["openssl", "rand", "-hex", "32"])
    compose(["up", "-d", "--pull", "never", "atlantis"], env = {"HOOK_SECRET":secret, "BOT_TOKEN":fs.read_file(root + "robot")})
    # Initialize the private volume before registering the webhook. Only
    # these two filesystem operations need root, never the Atlantis server.
    uid = server(["id", "-u"])
    if uid == "0":
        fail("Atlantis must run as a non-root user")
    for command in [["chmod", "0700"], ["chown", uid]]:
        compose(["exec", "-T", "--user", "0", "atlantis"] + command + ["/state"])
    if server(["stat", "-c", "%u:%a", "/state"]) != uid + ":700":
        fail("Expected private state owned by Atlantis")
    compose(["exec", "-T", "gitea", "curl", "-q", "-fsS", "--retry", "15", "--retry-connrefused", "--retry-delay", "1", "http://atlantis:4141/healthz"])
    request(repo + "/hooks", "author", {"type":"gitea", "active":True, "events":["pull_request","issue_comment"], "config":{"url":"http://atlantis:4141/events", "content_type":"json", "secret":secret}})
    services = sorted(compose(["ps", "--services", "--status", "running"]).splitlines())
    if services != ["atlantis", "gitea"]:
        fail("Both services must be running")
    report("up", ["Running locally: " + ", ".join(services)])

def status():
    print(compose(["ps"]))

def logs():
    for line in compose(["logs", "--no-log-prefix", "atlantis"]).splitlines():
        if line.startswith("{"):
            message = json.decode(line).get("msg", "")
            if message.startswith(("Handling Gitea", "Updating Gitea check status", "plan success", "apply success")):
                print(message)

def down():
    stop(root, current(root), _destroy)

def _destroy(project):
    compose(["down", "-v"])
    remaining = resources(project)
    for kind, ids in remaining.items():
        if ids:
            fail("Lab " + kind + " remains after teardown")
    report("down", ["Remaining lab resources: " + ", ".join(["{} {}s".format(len(ids), kind) for kind, ids in remaining.items()])])

def validate():
    in_project(root, _validate)

def _validate(project):
    source = request(repo + "/contents/" + stack, "author")
    changed = fs.read_file(seed + "/" + stack).replace("Hello from Atlantis", "Reviewed locally")
    commit = request(repo + "/contents/" + stack, "author", {"new_branch":"change", "sha":source["sha"], "content":encode(changed), "message":"Change demo greeting"}, "PUT")
    pr = request(repo + "/pulls", "author", {"title":"Change demo greeting", "head":"change", "base":"main"})
    if pr["number"] != 1 or pr["head"]["sha"] != commit["commit"]["sha"]:
        fail("Unexpected PR head")
    review_plan(pr)

def robot_feedback(comments, after):
    return [c["body"] for c in comments if c["id"] > after and c["user"]["login"] == "robot"]

def feedback(needle, after = 0):
    for i in range(30):
        comments = request(repo + "/issues/1/comments", "reviewer")
        for body in robot_feedback(comments, after):
            if "qa-hello" in body or "Error" in body or "Failed" in body:
                fail("Unexpected PR feedback. Check atmos lab logs")
            if needle in body and "demo-hello" in body:
                return body
        run(["sleep","1"])
    fail("Timed out awaiting Atlantis " + needle)

def server(args):
    return compose(["exec", "-T", "atlantis"] + args)

def verify_revision(revision):
    head = request(repo + "/pulls/1", "reviewer")["head"]["sha"]
    if head != revision or server(["git", "-C", checkout, "rev-parse", "HEAD"]) != revision:
        fail("The checkout or PR changed. Start over.")
    files = request(repo + "/pulls/1/files", "reviewer")
    if [f["filename"] for f in files] != [stack]:
        fail("Only the demo stack may change")
    expected = fs.read_file(seed + "/" + stack).replace("Hello from Atlantis", "Reviewed locally")
    if server(["cat", checkout + "/" + stack]) != expected.strip():
        fail("Unexpected demo change")

def approve(revision):
    in_project(root, _approve, [revision])

def _review(revision):
    review = request(repo + "/pulls/1/reviews", "reviewer", {"event":"APPROVED", "commit_id":revision, "body":"Reviewed demo greeting and saved plan for " + revision})
    if review["state"] != "APPROVED" or review["commit_id"] != revision:
        fail("Review does not match PR head")
    return review

def _apply():
    return request(repo + "/issues/1/comments", "reviewer", {"body":"atlantis apply -p demo-hello"})

def _approve(project, revision):
    if os.getenv("ATLANTIS_LAB_PROJECT", project) != project:
        fail("Lab changed during the approval test")
    if not revision or revision != fs.read_file(root + "revision"):
        fail("Supply the full reviewed SHA from atmos lab validate")
    if fs.exists(root + "approval"):
        fail("Approval already attempted. Start over.")
    verify_revision(revision)
    if plan_digest() != fs.read_file(root + "digest"):
        fail("The saved plan changed")
    result = review_once(root, project, lambda: _review(revision), _apply)
    if not result:
        fail("Lab changed or approval already attempted. Start over.")
    review, comment = result
    applied = feedback("Ran Apply", after = comment["id"])
    state = json.decode(server(["cat", "/state/demo-hello.tfstate"]))
    if state["outputs"]["message"]["value"] != "Reviewed locally (demo)" or server(["ls", "-A", "/state"]) != "demo-hello.tfstate":
        fail("Unexpected Terraform state")
    if plan_digest() != fs.read_file(root + "digest"):
        fail("Plan changed during apply")
    evidence = compose(["logs", "--no-log-prefix", "atlantis"])
    if "qa-hello" in evidence or "Handling Gitea Pull Request" not in evidence:
        fail("Unexpected webhook or project activity")
    for action in ["plan", "apply"]:
        if "atlantis/" + action + ": demo-hello' to 'success'" not in evidence:
            fail("Missing successful project check for " + action)
    report("approve", [
        "Review #{} by {}: {} {}".format(review["id"], review["user"]["login"], review["state"], review["commit_id"]),
        "PR comment: " + comment["body"],
        applied.splitlines()[0],
        "Applied plan SHA256: " + fs.read_file(root + "digest"),
        "demo-hello.tfstate: " + state["outputs"]["message"]["value"],
        "qa-hello: no plan, no apply, no state",
    ])

checkout = "/home/atlantis/.atlantis/repos/author/hello/1/default"

def plan_digest():
    plan = server(["find", checkout, "-name", "*.tfplan"])
    if not plan or "\n" in plan or "demo-hello" not in plan:
        fail("Expected exactly one saved demo plan")
    return server(["sha256sum", plan]).split()[0]

def review_plan(pr):
    revision = pr["head"]["sha"]
    body = feedback("Ran Plan")
    if "Reviewed locally (demo)" not in body:
        fail("Unexpected planned output")
    verify_revision(revision)
    digest = plan_digest()
    fs.write_file(root + "digest", digest)
    fs.write_file(root + "revision", revision)
    report("validate", [
        "Gitea PR #{}: {} @ {}".format(pr["number"], pr["title"], revision),
        stack + ": Hello from Atlantis -> Reviewed locally",
        body.splitlines()[0],
        next_line(body, "message ="),
        "Saved plan SHA256: " + digest,
    ])
    print("Review the change, then run atmos lab approve --revision=" + revision)

def next_line(body, needle):
    for line in body.splitlines():
        if needle in line:
            return line.strip()
    fail("Missing planned output")
