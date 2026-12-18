# Run the Atlantis walkthrough and bind each approval to one saved plan.

common = module.load("common.star")
docker = module.load("docker.star")
gitea = module.load("gitea.star")

# Keep the lock outside the files removed by teardown. Snapshot the project
# before waiting so an old down cannot follow a new up into the next run.
def start(directory, create, destroy = None, prepare = None, dev = False):
    # Serialize startup so two terminals cannot seed the same stack.
    fs.lock(
        directory + "lifecycle.lock", _start,
        args = [directory, create, common.current(directory), destroy, prepare, dev],
    )

def startup_complete(directory, project):
    # Containers can be running before webhook registration.
    marker = directory + "ready"
    return fs.exists(marker) and fs.read_file(marker) == project

def _start(directory, create, expected, destroy, prepare, dev):
    # Distinguish a running stack from an incomplete startup before creating anything.
    project = common.current(directory)
    if project != expected:
        fail("The local stack changed during startup. Try again.")

    # Finish the build before an explicit reset can remove saved data.
    if prepare != None and (not project or destroy != None):
        prepare()

    # Reset and create share the lock so a second caller cannot replace the run.
    if project and destroy != None:
        _reset(directory, project, destroy)
        project = None

    if project == None:
        create()
        return

    # A marker survives interrupted startup. Only report a running stack when
    # all three native instances belong to this generation and its network.
    if startup_complete(directory, project):
        docker.check_mode(directory, project, dev)
        resumed = docker.resume(project)
        if resumed:
            gitea.check_version()
            wait_for_atlantis(project)
        ready(already_running = not resumed)
        return

    (errors.build("The local Atlantis stack is incomplete.")
        .with_hint("Run `atmos atlantis up --reset` to discard this demo and start fresh.")
        .fail())

# Keep validation and approval on one generation, including the wait for
# feedback. A second approval must not queue behind an in-flight apply.
def in_project(directory, action, args = []):
    # Keep the operation on the run selected before waiting for the lock.
    project = common.current(directory)
    if not project:
        fail("Run `atmos atlantis up` first")

    return fs.lock(directory + "lifecycle.lock", _run, args = [directory, project, action, args])

def _run(directory, project, action, args):
    # Reject a command if another terminal replaced the stack while it waited.
    if not project or common.current(directory) != project:
        fail("Stack changed or stopped. Start over.")

    return action(project, *args)

def approval_refused(code, out, err):
    # The winner may have released the lock before the contender even starts.
    return bool(code) and "Applied plan" not in out and (
        "Another operation holds the lock on" in err or "Approval already attempted" in err
    )

def review_once(directory, project, review, apply):
    # Reserve before the first remote write. If the response is lost, never
    # retry an ambiguous apply against the same disposable PR.
    if common.current(directory) != project or fs.exists(directory + "approval"):
        return None

    fs.write_file(directory + "approval", project)
    result = review()
    if common.current(directory) != project:
        return None

    return (result, apply())

def reset_project(directory, expected, destroy):
    # Wait for active work, then remove only the run the caller observed.
    if expected != None:
        fs.lock(
            directory + "lifecycle.lock", _reset,
            args = [directory, expected, destroy],
            wait = True, timeout = "2m",
        )

def _reset(directory, expected, destroy):
    # Leave a newer run intact if cleanup waited behind a restart.
    if common.current(directory) != expected:
        return

    destroy(expected)
    for path in [
        "ready", "seed", "server.env", "author", "reviewer", "atlantis", "robot",
        "revision", "digest", "approval", "dev", "pending-bridge", "project",
    ]:
        if fs.exists(directory + path):
            fs.remove(directory + path, recursive = True)


def prepare_repository(directory):
    # Only the repository we push to Gitea uses S3. Local generation needs no provider.
    fs.mkdir(directory)
    common.run(["git", "init", "-q"], directory = directory)
    common.run(["cp", "-R", "components", "stacks", "atmos.yaml", directory])
    fs.remove(directory + "/stacks/deploy/local.yaml")

    for stage in ["demo", "qa"]:
        path = directory + "/stacks/deploy/" + stage + ".yaml"
        manifest = fs.read_file(path)
        local = "      backend_type: local\n      backend:\n        local:\n          path: " + stage + "-hello.tfstate"
        if manifest.count(local) != 1:
            fail("Expected one local backend in " + path)

        backend = fs.read_file("seed/backend.yaml").replace("STAGE", stage)
        replacement = "\n".join(["      " + line for line in backend.splitlines()])
        fs.write_file(path, manifest.replace(local, replacement), overwrite = True)

    common.run([
        "cp", "seed/bucket.tf", "seed/.terraform.lock.hcl",
        directory + "/components/terraform/hello/",
    ])
    generate(directory)

def generate(directory):
    # Require both deployments in the real generated repository configuration.
    atmos.atlantis("generate", "repo-config", working_directory = directory, output = "capture")
    check_projects(directory)

def check_projects(directory):
    config = yaml.decode(fs.read_file(directory + "/atlantis.yaml"))
    if sorted([p["name"] for p in config["projects"]]) != ["demo-hello", "qa-hello"]:
        fail("Expected both projects")

def up(reset = False, dev = False):
    # Start three native services on a dedicated Docker bridge and register the webhook.
    docker.check_host(dev)
    docker.prepare_directory()
    start(
        common.root,
        lambda: _up(dev),
        destroy = _destroy if reset else None,
        prepare = lambda: docker.prepare_runner(dev),
        dev = dev,
    )

def _up(dev):
    # Run startup under the lifecycle lock, in the order the services need each other.
    docker.check_prerequisites()
    project = docker.start_dependencies(dev)

    gitea.check_version()
    gitea.create_accounts()
    gitea.create_repository()

    prepare_repository(common.seed)
    gitea.push_stacks()

    _connect_atlantis(project)

    fs.write_file(common.root + "ready", project)
    print("Stack local: emulator.gitea, emulator.atlantis-aws (Floci), container.atlantis")
    ready()

def _connect_atlantis(project):
    # Start the server and register its webhook with the same webhook secret.
    secret = common.run(["openssl", "rand", "-hex", "32"])
    fs.write_file(common.root + "server.env", "\n".join([
        "ATLANTIS_GITEA_WEBHOOK_SECRET=" + secret,
        "ATLANTIS_GITEA_TOKEN=" + fs.read_file(common.root + "atlantis"),
        "",
    ]))

    docker.native("atlantis", "up")
    wait_for_atlantis(project)
    gitea.register_webhook(secret)

# Browser URLs use host loopback. Webhooks and Git traffic use service DNS.
atlantis_url = "http://127.0.0.1:4141"

def _browser_links():
    # Keep both URLs visible in terminals without clickable links.
    return (
        "- **Gitea repository** " + gitea.repository_url +
        "\n- **Atlantis dashboard** " + atlantis_url
    )

def ready(already_running = False):
    # Show the next steps once the local stack is ready.
    title = "Local Atlantis is already running" if already_running else "Local Atlantis is ready"
    steps.style(markdown = True, content = """## {}

{}

### Try it

1. Run `atmos atlantis open` to visit both services in your browser.
2. Run `atmos atlantis validate` to open a pull request for `demo-hello`.
3. Review the plan in Gitea. QA should have no changes.

Run `atmos atlantis down` to stop the demo or `atmos atlantis reset` to delete it.
""".format(title, _browser_links()))

def open_browser(headless = False):
    # Open both published services through Atmos or print their URLs for headless use.
    in_project(common.root, _open_browser, [headless])

def _open_browser(project, headless):
    # Verify the published ports belong to this run before contacting localhost.
    docker.inspect_stack(project, require_browser = True)
    for url, identity in [(gitea.repository_url, "author/hello"), (atlantis_url, "Atlantis")]:
        page = steps.http(
            url = url,
            follow_redirects = False,
            expect = {"status": [200]},
            timeout = "8s",
            output = "none",
        )
        if identity not in page.value:
            fail("Unexpected response from `{}`".format(url))
    steps.style(markdown = True, content = _browser_links())

    if not headless:
        browser.open(gitea.repository_url)
        browser.open(atlantis_url)

def wait_for_atlantis(project):
    # Check the host endpoint here. The PR and bot feedback prove webhook delivery.
    docker.inspect_stack(project, require_browser = True)
    steps.http(
        name = "Waiting for Atlantis",
        url = atlantis_url + "/healthz",
        follow_redirects = False,
        expect = {"status": [200]},
        retry = {"max_attempts": 15, "initial_delay": "1s", "backoff_strategy": "constant"},
        timeout = "5s",
        output = "none",
    )

def check_shell():
    # Release the lifecycle lock before handing the terminal to the user.
    in_project(common.root, _check_shell)

def _check_shell(project):
    if "atlantis" not in docker.inspect_stack(project)[1]:
        fail("Run `atmos atlantis up` first")

def status():
    # Show the live services discovered by Atmos.
    in_project(common.root, docker.show_status)

def logs(follow = False):
    if not follow:
        in_project(common.root, docker.show_logs)
        return

    # Follow this exact container outside the lock so validate, approve and down can run.
    container_id = in_project(common.root, docker.log_container)
    docker.follow_logs(container_id)

def _check_owner(project):
    if os.getenv("ATLANTIS_PROJECT", project) != project:
        fail("The local stack changed. Refusing to stop a different run.")

def down():
    project = common.current(common.root)
    if not project:
        ui.info("No local Atlantis stack to stop")
        return

    _check_owner(project)
    stop(common.root, project, docker.stop_services)

def stop(directory, project, suspend):
    # Preserve every local marker, including the single-use approval.
    fs.lock(
        directory + "lifecycle.lock", _run,
        args = [directory, project, suspend, []],
        wait = True, timeout = "2m",
    )

def _destroy(project):
    _check_owner(project)
    docker.remove_services(project)

def reset():
    project = common.current(common.root)
    if not project:
        ui.info("No local Atlantis stack to reset")
        return

    reset_project(common.root, project, _destroy)

def validate():
    # Open a demo-only PR and save its reviewed plan digest.
    in_project(common.root, _validate)

def _validate(project):
    # Change only demo so QA provides a control for project selection.
    docker.inspect_stack(project, require_browser = True)
    if fs.exists(common.root + "approval"):
        (errors.build("Approval has already been attempted.")
            .with_hint("Check `atmos atlantis logs` for the result before starting over.")
            .fail())
    review_plan(gitea.open_pull_request())

# Review and apply
# The commit identifies the source. The digest identifies the plan produced from it.

def verify_revision(revision):
    # Compare the PR and Atlantis checkout with the one expected demo edit.
    head = gitea.request(common.repo + "/pulls/1", "reviewer")["head"]["sha"]
    if head != revision or docker.server(["git", "-C", checkout, "rev-parse", "HEAD"]) != revision:
        fail("The checkout or PR changed. Start over.")

    files = gitea.request(common.repo + "/pulls/1/files", "reviewer")
    if [f["filename"] for f in files] != [common.stack]:
        fail("Only the demo stack may change")

    expected = fs.read_file(common.seed + "/" + common.stack).replace(
        "Hello from Atlantis", "Reviewed locally",
    )
    if docker.server(["cat", checkout + "/" + common.stack]) != expected.strip():
        fail("Unexpected demo change")

def approve(revision):
    # Review only the exact PR head and saved plan inspected during validation.
    in_project(common.root, _approve, [revision])

def _apply():
    # Ask Atlantis to apply only the saved demo plan through a PR comment.
    revision = fs.read_file(common.root + "revision")
    digest = fs.read_file(common.root + "digest")
    docker.server(["mkdir", "/tmp/approved-" + revision + "-" + digest])

    return gitea.request(
        common.repo + "/issues/1/comments", "reviewer", {"body": "atlantis apply -p demo-hello"},
        title = "Requesting the reviewed apply",
    )

def _check_reviewed_plan(project, revision):
    # Recheck the reviewed inputs before posting the apply command.
    ui.info("Checking the reviewed revision and saved plan")
    docker.inspect_stack(project, require_browser = True)

    if os.getenv("ATLANTIS_PROJECT", project) != project:
        fail("Stack changed during the approval test")

    if not revision or revision != fs.read_file(common.root + "revision"):
        fail("Supply the full reviewed SHA from `atmos atlantis validate`")

    if fs.exists(common.root + "approval"):
        fail("Approval already attempted. Start over.")

    verify_revision(revision)

    # Re-planning can replace a plan even if the PR revision is unchanged.
    if plan_digest() != fs.read_file(common.root + "digest"):
        fail("The saved plan changed")

def _approve(project, revision):
    _check_reviewed_plan(project, revision)

    result = review_once(common.root, project, lambda: gitea.review(revision), _apply)
    if not result:
        fail("Stack changed or approval already attempted. Start over.")

    accepted, comment = result
    applied = gitea.feedback("Ran Apply", after = comment["id"])

    _verify_apply()
    _show_apply_result(accepted, comment, applied)

def _verify_apply():
    if plan_digest() != fs.read_file(common.root + "digest"):
        fail("Plan changed during apply")

    evidence = docker.native("atlantis", "logs")
    if "qa-hello" in evidence or "Handling Gitea Pull Request" not in evidence:
        fail("Unexpected webhook or project activity")

    for action in ["plan", "apply"]:
        if "atlantis/" + action + ": demo-hello' to 'success'" not in evidence:
            fail("Missing successful project check for " + action)

def _show_apply_result(accepted, comment, applied):
    print("\n".join([
        "Review #{} by {}: {} {}".format(
            accepted["id"], accepted["user"]["login"], accepted["state"], accepted["commit_id"],
        ),
        "PR comment: " + comment["body"],
        applied.splitlines()[0],
        "Applied plan SHA256: " + fs.read_file(common.root + "digest"),
        "qa-hello: no plan, no apply",
    ]))

    steps.style(markdown = True, content = """## Demo applied

Atlantis applied the reviewed plan for `demo-hello`. QA was not targeted.

Run `atmos atlantis down` to stop the demo. Use `atmos atlantis reset` to delete it.
""")

checkout = "/home/atlantis/.atlantis/repos/author/hello/1/default"

def _saved_plan():
    # Fingerprint the one saved demo plan so approval can detect a replacement.
    plan = docker.server(["find", checkout, "-name", "*.tfplan"])
    if not plan or "\n" in plan or "demo-hello" not in plan:
        fail("Expected exactly one saved demo plan")
    return plan

def plan_digest():
    return docker.server(["sha256sum", _saved_plan()]).split()[0]

def _inspect_plan():
    # A same-head replan can replace PLANFILE after a bot comment. Render and
    # hash one private copy, then require the live plan to still match it.
    snapshot = docker.server(["mktemp", "/tmp/atmos-review.XXXXXXXX"])
    defer(docker.server, ["rm", "-f", snapshot])
    docker.server(["cp", _saved_plan(), snapshot])
    digest = docker.server(["sha256sum", snapshot]).split()[0]
    output = docker.server([
        "terraform", "-chdir=" + checkout + "/components/terraform/hello",
        "show", "-no-color", snapshot,
    ])
    if digest != plan_digest():
        fail("The saved plan changed during review. Validate the new plan.")
    return output, digest

def save_review(directory, revision, digest):
    # Check both markers before filling in either half of an interrupted review.
    missing = []
    for name, value in [("digest", digest), ("revision", revision)]:
        path = directory + name
        if not fs.exists(path):
            missing.append((path, value))
        elif fs.read_file(path) != value:
            (errors.build("The previously reviewed revision or saved plan changed.")
                .with_hint("Run `atmos atlantis up --reset` to discard this demo and start a new review.")
                .fail())
    for path, value in missing:
        fs.write_file(path, value)

def review_plan(pr):
    # Save the revision and plan digest together only after verifying the demo change.
    revision = pr["head"]["sha"]
    body = gitea.feedback("Ran Plan")
    verify_revision(revision)
    output, digest = _inspect_plan()
    if "Reviewed locally (demo)" not in output or "aws_s3_bucket.hello" not in output:
        fail("Expected the reviewed demo message and bucket in the saved plan")
    verify_revision(revision)

    # Keep Gitea text literal inside the review block.
    summary = "\n".join([
        "Gitea PR #{}: {}".format(pr["number"], pr["title"]),
        "Revision: " + revision,
        common.stack + ": Hello from Atlantis -> Reviewed locally",
        body.splitlines()[0],
        next_line(output, "message ="),
        "Saved plan SHA256: " + digest,
    ])
    if "{{" in summary or "```" in summary:
        fail("Unexpected formatting in the plan summary")

    save_review(common.root, revision, digest)

    ui.success("Atlantis saved the demo-hello plan")
    steps.style(markdown = True, content = """## Review the saved plan

```text
{}
```

Review the change and plan in Gitea.

{}/pulls/{}

**Only after review**, apply this exact revision.

```shell
atmos atlantis approve --revision={}
```
""".format(summary, gitea.repository_url, pr["number"], revision))

def next_line(body, needle):
    # Extract one expected plan line without printing the entire Terraform response.
    for line in body.splitlines():
        if needle in line:
            return line.strip()
    fail("Missing planned output")
