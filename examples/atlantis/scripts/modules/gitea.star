root = "../../.context/atlantis-lab/"
repo = "/repos/author/hello"
seed = root + "seed"
stack = "stacks/deploy/demo.yaml"

def run(args, data = None, env = {}, directory = "."):
    result = exec.run(args, stdin = data, env = env, working_directory = directory, output = "capture", check = False)
    if result.exit_code:
        fail(args[0] + " failed: " + result.stderr[:400])
    return result.stdout.strip()

def compose(args, data = None, env = {}):
    project = fs.read_file(root + "project")
    if len(project) != 21 or not project.startswith("hello") or not project.isalnum():
        fail("Unexpected lab identifier")
    return run(["docker", "compose", "-f", "compose.yaml", "-p", project] + args, data, env)

def request(path, user = "", body = None, method = "POST"):
    config = ""
    if user:
        config = 'header = "Authorization: token ' + fs.read_file(root + user) + '"\n'
    if body != None:
        config += 'request = "' + method + '"\nheader = "Content-Type: application/json"\ndata = ' + json.encode(json.encode(body)) + '\n'
    result = compose(["exec", "-T", "gitea", "curl", "-q", "-fsS", "--config", "-", "http://gitea:3000/api/v1" + path], config)
    return json.decode(result) if result else None

def account(name):
    admin = ["exec", "-T", "-u", "git", "gitea", "gitea", "admin", "user"]
    compose(admin + ["create", "--username", name, "--email", name + "@example.org", "--random-password", "--must-change-password=false"])
    token = compose(admin + ["generate-access-token", "--username", name, "--token-name", "lab", "--scopes", "all", "--raw"])
    fs.write_file(root + name, token)
