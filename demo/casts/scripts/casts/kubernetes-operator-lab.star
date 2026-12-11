# Run from demo/casts with the checkout's Atmos on PATH.
load("../../../../operator/tests/cluster.star", "configure_instances", "flux_emulators", "prepare_fixtures", "run", "until")
load("../../../../operator/tests/review.star", "ROUTE", "api", "branch_indexed", "commit", "git")

def prepare_lab():
    root = fs.resolve("../..")
    work = fs.mkdtemp(prefix="operator-cast-", dir=root + "/.context")
    prepare_fixtures(root, work)
    s, image, _ = flux_emulators(root, work)
    # Mirror the checkout layout so the recorder fingerprints the same relative
    # project and output paths during generation and offline validation.
    fs.mkdir(work + "/examples")
    project = work + "/examples/kubernetes-operator"
    s["checkout"] = project
    run(["cp", "-R", root + "/examples/kubernetes-operator", project])
    path = project + "/components/kubernetes/source/repository.yaml"
    fs.write_file(path, fs.read_file(path).replace("https://example.org/platform/operator-demo.git", s["source"]), overwrite=True)
    api(s, "user/repos", "POST", {"name": "source", "private": False, "default_branch": "main"})
    api(s, ROUTE + "/collaborators/reviewer", "PUT", {"permission": "write"})
    git(s, ["init", "-qb", "main"])
    git(s, ["remote", "add", "origin", s["url"] + "/author/source.git"])
    path = project + "/stacks/demo.yaml"
    desired = fs.read_file(path)
    fs.write_file(path, desired.replace("Hello from the reviewed stack", "Initial message"), overwrite=True)
    commit(s, "Add the operator example")
    git(s, ["checkout", "-qb", "feature"])
    fs.write_file(path, desired, overwrite=True)
    commit(s, "Change the Terraform message")
    head = git(s, ["rev-parse", "HEAD"])
    until("the pull request branch", lambda: branch_indexed(s, head))
    pr = api(s, ROUTE + "/pulls", "POST", {"head": "feature", "base": "main", "title": "Change the Terraform message"}).data
    def command(args):
        return atmos.run(args, working_directory=project, output="capture")
    # Use the same locked plugin installation that was built for this disposable cluster.
    consumer = os.getenv("ATMOS_OPERATOR_TEST_PROJECT")
    configuration = yaml.decode(fs.read_file(project + "/atmos.yaml"))
    configuration["plugins"] = yaml.decode(fs.read_file(consumer + "/atmos.yaml"))["plugins"]
    fs.write_file(project + "/atmos.yaml", json.encode(configuration), overwrite=True)
    run(["cp", consumer + "/.atmos.plugins.lock.yaml", project])
    command(["kubernetes", "apply", "namespace", "-s", "demo"])
    configure_instances(project, work, "default", "operator-demo")
    command(["plugin", "run", "operator", "--", "install", "--instance", "operator-bar", "--image", image])
    for component in ["access", "source"]:
        command(["kubernetes", "apply", component, "-s", "demo"])
    # The sandbox is local. Keep credentials and kubeconfig outside the recording.
    recording_env = {
        "ATMOS_THEME": "MaterialDesignColors",
        "KUBECONFIG": work + "/kubeconfig",
        "PR_HEAD_SHA": head, "PR_API": s["url"] + "/api/v1/" + ROUTE + "/pulls/" + str(pr["number"]),
        "COMMENTS_API": s["url"] + "/api/v1/" + ROUTE + "/issues/" + str(pr["number"]) + "/comments",
        "AUTHOR_NETRC": work + "/author.netrc", "REVIEWER_NETRC": work + "/reviewer.netrc",
        "GITHUB_STEP_SUMMARY": work + "/preview.md", "AWS_ENDPOINT_URL_S3": s["endpoint"],
        "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_DEFAULT_REGION": "us-east-1",
    }
    fs.mkdir(work + "/demo")
    run(["cp", "-R", root + "/demo/casts", work + "/demo/casts"])
    cast_path = "/website/static/casts/examples/kubernetes-operator/reviewed-apply.cast"
    fs.mkdir(work + "/website/static/casts/examples/kubernetes-operator", parents=True)
    atmos.run(["./scripts/casts/kubernetes-operator.star"], working_directory=work + "/demo/casts", env=recording_env, output="stream")
    run(["cp", work + cast_path, root + cast_path])

prepare_lab()
