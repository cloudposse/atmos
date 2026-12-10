load("cluster.star", "BUCKET", "aws", "check", "fixture", "resource", "run", "until")

ROUTE = "repos/author/source"

def operator(args, **options):
    summary = options.get("env", {}).get("GITHUB_STEP_SUMMARY")
    if summary:
        args = args + ["--summary-file", summary]
    return atmos.run(["plugin", "run", "operator", "--", "--kubeconfig", os.getenv("KUBECONFIG")] + args,
                     working_directory=os.getenv("ATMOS_OPERATOR_TEST_PROJECT"), output="capture", **options)

def api(s, path, method="GET", body=None, user="author", check=True):
    args = ["curl", "--fail-with-body", "-sS", "--netrc-file", s["work"] + "/" + user + ".netrc",
            "-X", method, "-H", "Content-Type: application/json", s["url"] + "/api/v1/" + path]
    if body != None:
        args += ["--data-binary", "@-"]
    return run(args, stdin=json.encode(body) if body != None else None, check=check)

def git(s, args):
    return run(["git", "-C", s.get("checkout", s["work"] + "/source"), "-c", "commit.gpgsign=false"] + args, env={
        "GIT_AUTHOR_NAME": "Demo", "GIT_AUTHOR_EMAIL": "demo@localhost",
        "GIT_COMMITTER_NAME": "Demo", "GIT_COMMITTER_EMAIL": "demo@localhost",
        "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "http." + s["url"] + "/.extraHeader",
        "GIT_CONFIG_VALUE_0": "Authorization: Basic " + s["git_auth"],
    }).stdout.strip()

def commit(s, message):
    git(s, ["add", "."])
    git(s, ["commit", "-qm", message])
    git(s, ["push", "-q", "origin", "HEAD"])

def dependent(repo, value):
    obj = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "dependent"}, "data": {"release": value}}
    fs.write_file(repo + "/resources/dependent.yaml", json.encode(obj), overwrite=True)

def propose(root, s, ip, workflow=None):
    repo = s["work"] + "/source"
    api(s, "user/repos", "POST", {"name": "source", "private": False, "default_branch": "main"})
    api(s, ROUTE + "/collaborators/reviewer", "PUT", {"permission": "write"})
    run(["cp", "-R", root + "/operator/demo", repo])
    seed = repo + "/components/terraform/seed"
    run(["cp", "-R", root + "/tests/fixtures/scenarios/terraform-floci-dag/components/terraform/seed", seed])
    fs.write_file(seed + "/backend.tf", """terraform {
  backend "kubernetes" {
    secret_suffix     = "operator-seed"
    namespace         = "default"
    in_cluster_config = true
  }
}
""", overwrite=True)
    stack = repo + "/stacks/deploy/local.yaml"
    fs.write_file(stack, fs.read_file(stack).replace("FLOCI_URL", "http://" + ip + ":4566"), overwrite=True)
    git(s, ["init", "-qb", "main"])
    git(s, ["remote", "add", "origin", s["url"] + "/author/source.git"])
    if workflow:
        fs.mkdir(repo + "/.gitea/workflows", parents=True)
        fs.write_file(repo + "/.gitea/workflows/plan.yaml", workflow)
    commit(s, "Initial component")
    git(s, ["checkout", "-qb", "feature"])
    fs.mkdir(repo + "/resources")
    manifests = fs.read_file(repo + "/resources.yaml.in").replace("REPOSITORY_URL", s["source"])
    fs.write_file(repo + "/resources/infra.yaml", manifests)
    fixture(s["work"], "preview-repository", manifests.split("\n---\n", 1)[0])
    dependent(repo, "first")
    fs.write_file(repo + "/resources/kustomization.yaml", """apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources: [infra.yaml, dependent.yaml]
""")
    commit(s, "Propose infrastructure and its dependent")
    return repo

def branch_indexed(s, sha):
    response = api(s, ROUTE + "/branches/feature", check=False)
    return response.exit_code == 0 and response.data["commit"]["id"] == sha

def plan(revision, env={}):
    result = operator(["branch-plan", "--service-account", "demo-runner", "demo", revision, "local", "example"], env=env).stdout.strip()
    check(regex.search("^plan-[a-f0-9]{64}$", result), "Missing reviewed plan ID")
    return result

def host_preview(s, sha, pr):
    summary = s["work"] + "/pr-summary.md"
    plan(sha, env={"GITHUB_STEP_SUMMARY": summary})
    message = fs.read_file(summary)
    check("terraform_data.demo" in message, "PR summary does not contain the plan")
    api(s, ROUTE + "/issues/{}/comments".format(pr), "POST", {"body": message})

def review_and_merge(s, sha, on_pr=host_preview):
    until("Gitea to index the feature commit", lambda: branch_indexed(s, sha))
    pr = api(s, ROUTE + "/pulls", "POST", {"head": "feature", "base": "main", "title": "Review infrastructure"}).data["number"]
    on_pr(s, sha, pr)
    tree = git(s, ["rev-parse", "HEAD^{tree}"])
    objects = aws(s["endpoint"], ["s3api", "list-objects-v2", "--bucket", BUCKET]).data["Contents"]
    check(any([tree in obj["Key"] for obj in objects]), "No planfile for the reviewed tree")
    path = ROUTE + "/pulls/" + str(pr)
    review = api(s, path + "/reviews", "POST", {"event": "APPROVED", "body": "Reviewed plan"}, user="reviewer")
    check(review.data["state"].upper() == "APPROVED", "Gitea did not record the second user's approval")
    api(s, path + "/merge", "POST", {"Do": "merge"})
    git(s, ["checkout", "-q", "main"])
    git(s, ["pull", "-q", "--ff-only", "origin", "main"])
    check(git(s, ["rev-parse", "HEAD"]) != sha, "Expected a merge commit")
    return tree

def output_message():
    data = resource("secret", "demo-outputs")["data"]["message"]
    return run(["openssl", "base64", "-d", "-A"], stdin=data).data
