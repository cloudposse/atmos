# Race approvals for one reviewed head, then reject replay of a successful apply.

atlantis = module.load("../scripts/atlantis.star")
common = module.load("../scripts/common.star")
docker = module.load("../scripts/docker.star")
gitea = module.load("../scripts/gitea.star")

revision = ctx.flags["revision"]
project = fs.read_file(common.root + "project")
if not revision or revision != fs.read_file(common.root + "revision"):
    fail("Supply the full reviewed SHA from `atmos atlantis validate`")

def attempt():
    # Run approval in a separate CLI process so contenders share only the on-disk lock.
    result = atmos.atlantis(
        "approve", "--revision=" + revision,
        env = {"ATLANTIS_PROJECT": project},
        output = "capture",
        check = False,
    )
    return (result.exit_code, result.stdout, " ".join(result.stderr.split()))

# Race two reviewers, then try again after the winner has released the lock.
# The second refusal must come from the saved approval marker.
results = steps.parallel(functions = [attempt, attempt])

success = [out for code, out, err in results if code == 0]
busy = [err for code, out, err in results if atlantis.approval_refused(code, out, err)]
if len(success) != 1 or len(busy) != 1:
    fail("Expected one successful approval and one refused contender")

print(success[0].strip())

code, out, err = attempt()
if not code or "Approval already attempted" not in err or "Applied plan" in out:
    fail("A repeated approval must fail without reporting an apply")
if fs.read_file(common.root + "project") != project:
    fail("Stack changed during the approval test")

# Check the PR itself. A local error could still follow a successful API write.
docker.inspect_stack(project, require_browser = True)
comments = gitea.request(common.repo + "/issues/1/comments", "reviewer")
commands = [c for c in comments if c["body"] == "atlantis apply -p demo-hello"]
login = gitea.bot_login(common.root)
responses = [c for c in comments if c["user"]["login"] == login and "Ran Apply" in c["body"]]

if len(commands) != 1 or len(responses) != 1 or responses[0]["id"] <= commands[0]["id"]:
    fail("Expected a single apply request followed by one Atlantis response")

print("Concurrent and repeated approvals refused. Gitea request #{} precedes response #{}.".format(
    commands[0]["id"], responses[0]["id"],
))
