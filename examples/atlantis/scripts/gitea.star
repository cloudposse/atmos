# Seed author/hello, open a pull request and review it as a separate user.

common = module.load("common.star")

# Gitea API and demo identities
# The author opens the PR, the reviewer approves it and Atlantis reports results.

repository_url = "http://127.0.0.1:3002/author/hello"
api_url = "http://127.0.0.1:3002/api/v1"

def request(path, user = "", body = None, method = "POST", title = "Contacting Gitea", basic = ""):
    # Use the verified host port. Never retry a write or follow a credential-bearing redirect.
    headers = {"Content-Type": "application/json"}
    if basic:
        headers["Authorization"] = "Basic " + encode(basic)
    elif user:
        headers["Authorization"] = "token " + fs.read_file(common.root + user)

    result = steps.http(
        name = title,
        url = api_url + path,
        method = "GET" if body == None else method,
        headers = headers,
        body = "" if body == None else json.encode(body),
        follow_redirects = False,
        expect = {"status": [200] if body == None else [200, 201, 204]},
        timeout = "10s",
        output = "none",
    )

    return result.data if result.value else None

def create_accounts():
    # Keep each generated password in memory only until Gitea issues its token.
    for name in ["author", "reviewer", "atlantis"]:
        password = common.run(["openssl", "rand", "-hex", "24"])
        request(
            "/admin/users",
            basic = "atmos:atmos",
            title = "Creating `" + name + "`",
            body = {
                "username": name,
                "email": name + "@example.org",
                "password": password,
                "must_change_password": False,
            },
        )

        token = request(
            "/users/" + name + "/tokens",
            basic = name + ":" + password,
            title = "Issuing a token for `" + name + "`",
            body = {
                "name": "atlantis",
                "scopes": ["all"],
            },
        )

        if not token or not token.get("sha1"):
            fail("Missing Gitea token for `{}`".format(name))
        fs.write_file(common.root + name, token["sha1"])

def encode(value):
    # Keep file contents on one line for the Gitea contents API.
    return common.run(["base64"], value).replace("\n", "")

def create_repository():
    # Let the reviewer approve PRs and the bot post results in the author's repository.
    repository = request("/user/repos", "author", {
        "name": "hello",
        "auto_init": True,
        "private": False,
        "default_branch": "main",
    }, title = "Creating the Gitea repository")
    if repository["clone_url"] != "http://gitea:3000/author/hello.git":
        fail("Atlantis needs the internal Gitea clone URL")

    for user in ["reviewer", "atlantis"]:
        request(
            common.repo + "/collaborators/" + user, "author", {"permission": "write"}, "PUT",
            title = "Granting repository access to `{}`".format(user),
        )

def push_stacks():
    # Send only the demo files, keeping local credentials out of the initial commit.
    paths = [
        "atmos.yaml",
        "atlantis.yaml",
        common.stack,
        "stacks/deploy/qa.yaml",
        "components/terraform/hello/main.tf",
        "components/terraform/hello/bucket.tf",
        "components/terraform/hello/.terraform.lock.hcl",
    ]

    files = [
        {
            "operation": "create",
            "path": path,
            "content": encode(fs.read_file(common.seed + "/" + path)),
        }
        for path in paths
    ]

    request(common.repo + "/contents", "author", {
        "files": files,
        "message": "Seed both stacks",
    }, title = "Pushing the demo and QA stacks")

def bot_login(directory):
    # Existing stacks keep their original Gitea account until teardown.
    if fs.exists(directory + "robot") and not fs.exists(directory + "atlantis"):
        return "robot"
    return "atlantis"

def bot_feedback(comments, after, login):
    # Ignore user comments and bot replies from earlier commands.
    return [c["body"] for c in comments if c["id"] > after and c["user"]["login"] == login]

def feedback(needle, after = 0):
    title = "Waiting for Atlantis to " + (
        "apply the reviewed plan" if needle == "Ran Apply" else "plan `demo-hello`"
    )

    # Only the read loop runs inside the spinner. Never retry a PR mutation.
    if hasattr(ui, "spin"):
        return ui.spin(title, lambda: _wait_for_feedback(needle, after))

    ui.info(title)
    return _wait_for_feedback(needle, after)

def _wait_for_feedback(needle, after):
    # Wait for a new bot reply about demo and reject any unexpected QA work.
    login = bot_login(common.root)
    for i in range(30):
        comments = request(common.repo + "/issues/1/comments", "reviewer")
        for body in bot_feedback(comments, after, login):
            if "qa-hello" in body or "Error" in body or "Failed" in body:
                (errors.build("Atlantis reported a failure or unexpected QA activity.")
                    .with_hint("Check `atmos atlantis logs` and the Gitea pull request.")
                    .fail())
            if needle in body and "demo-hello" in body:
                return body

        if i < 29:
            steps.sleep(timeout = "1s", output = "none")

    (errors.build("Timed out waiting for Atlantis feedback.")
        .with_hint("Check `atmos atlantis logs` and the Gitea pull request.")
        .fail())

def review(revision):
    # Attach the review to the exact commit the user inspected.
    review = request(common.repo + "/pulls/1/reviews", "reviewer", {
        "event": "APPROVED",
        "commit_id": revision,
        "body": "Reviewed demo greeting and saved plan for " + revision,
    }, title = "Recording the review in Gitea")

    if review["state"] != "APPROVED" or review["commit_id"] != revision:
        fail("Review does not match PR head")
    return review

def open_pull_request():
    # A previous validation may have stopped after Gitea accepted the PR.
    pulls = request(common.repo + "/pulls?state=all", "author")
    if pulls:
        pr = pulls[0]
        if (len(pulls) != 1 or pr["number"] != 1 or pr["state"] != "open" or
            pr["user"]["login"] != "author" or pr["title"] != "Change demo greeting" or
            pr["head"]["ref"] != "change" or pr["base"]["ref"] != "main" or
            pr["head"]["repo"]["full_name"] != "author/hello"):
            errors.build("Unexpected pull request in the demo repository.").with_hint(
                "Inspect the pull request in Gitea before retrying.",
            ).fail()
        ui.info("Resuming validation of Gitea PR #1")
        return pr

    # Change only the demo stack so QA provides a control.
    source = request(common.repo + "/contents/" + common.stack, "author")
    changed = fs.read_file(common.seed + "/" + common.stack).replace(
        "Hello from Atlantis", "Reviewed locally",
    )

    commit = request(common.repo + "/contents/" + common.stack, "author", {
        "new_branch": "change",
        "sha": source["sha"],
        "content": encode(changed),
        "message": "Change demo greeting",
    }, "PUT")

    pr = request(common.repo + "/pulls", "author", {
        "title": "Change demo greeting",
        "head": "change",
        "base": "main",
    }, title = "Opening the demo pull request in Gitea")

    if pr["number"] != 1 or pr["head"]["sha"] != commit["commit"]["sha"]:
        fail("Unexpected PR head")
    return pr

def register_webhook(secret):
    # Register only after readiness so Gitea's first delivery reaches the server.
    request(common.repo + "/hooks", "author", {
        "type": "gitea",
        "active": True,
        "events": ["pull_request", "issue_comment"],
        "config": {
            "url": "http://atlantis:4141/events",
            "content_type": "json",
            "secret": secret,
        },
    }, title = "Registering the Gitea webhook")

def check_version():
    version = steps.http(
        url = api_url + "/version",
        follow_redirects = False,
        expect = {"status": [200]},
        timeout = "5s",
        output = "none",
    )
    if not version.data.get("version"):
        fail("Unexpected Gitea version response")
