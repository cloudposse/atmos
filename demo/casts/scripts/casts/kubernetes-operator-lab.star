# Run from demo/casts with the checkout's Atmos on PATH.
load("../../../../operator/tests/cluster.star", "check", "configure_instances", "fixture", "resource", "flux_emulators", "prepare_fixtures", "run", "until")
load("../../../../operator/tests/review.star", "ROUTE", "api", "branch_indexed", "commit", "git")

def verify_shortcuts(work, consumer, image):
    # Exercise a separate two-installation client against the same K3s fixture.
    project = work + "/instance-client"
    fs.mkdir(project)
    for file in ["atmos.yaml", ".atmos.plugins.lock.yaml"]:
        run(["cp", consumer + "/" + file, project])
    namespaces = ["operator-demo", "operator-neighbor"]
    configure_instances(project, work, *namespaces)
    objects = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": namespaces[1]}}]
    for ns in namespaces:
        objects.append({"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent",
                        "metadata": {"name": "probe", "namespace": ns},
                        "spec": {"repositoryRef": {"name": "unused"}, "stack": "test", "component": "probe",
                                 "kind": "terraform", "suspend": True, "approvePlan": "reviewed"}})
    fixture(work, "diagnostic-target", "\n---\n".join([json.encode(obj) for obj in objects]))
    def invoke(args):
        return atmos.run(args, working_directory=project, output="capture")
    invoke(["operator", "install", "--instance", "operator-bar", "--image", image])
    for ns in namespaces:
        run(["kubectl", "-n", ns, "rollout", "status", "deployment/atmos-operator", "--timeout=2m"])
    for ns, opts in [(namespaces[0], []), (namespaces[1], ["--instance", "operator-bar"])]:
        result = invoke(["operator", "logs", "--tail", "1"] + opts)
        check("[" + ns + "/atmos-operator-" in result.stdout, "Shortcut read logs outside " + ns)
    invoke(["operator", "plan", "probe", "--instance", "operator-bar"])
    invoke(["operator", "reconcile", "probe"])
    for ns, approval in zip(namespaces, ["reviewed", ""]):
        spec = resource("atmoscomponent", "probe", ns)["spec"]
        check(spec["reconcileRequest"] and spec.get("approvePlan", "") == approval, "Wrong target for plan or reconcile")
    check("[" + namespaces[1] + "/" in invoke(["plugin", "run", "operator", "--", "logs", "--instance", "operator-bar", "--tail", "1"]).stdout, "Qualified invocation failed")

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
    settings = configuration["plugins"]["packages"]["operator"]["config"]
    configuration["plugins"] = yaml.decode(fs.read_file(consumer + "/atmos.yaml"))["plugins"]
    configuration["plugins"]["packages"]["operator"]["config"] = settings
    fs.write_file(project + "/atmos.yaml", json.encode(configuration), overwrite=True)
    run(["cp", consumer + "/.atmos.plugins.lock.yaml", project])
    command(["kubernetes", "apply", "namespace", "-s", "demo"])
    command(["operator", "install", "--image", image])
    verify_shortcuts(work, consumer, image)
    for component in ["access", "source", "delivery"]:
        command(["kubernetes", "apply", component, "-s", "demo"])
    # The sandbox is local. Keep credentials and kubeconfig outside the recording.
    recording_env = {
        "ATMOS_THEME": "MaterialDesignColors",
        "KUBECONFIG": work + "/kubeconfig",
        "PR_HEAD_SHA": head, "PR_API": s["url"] + "/api/v1/" + ROUTE + "/pulls/" + str(pr["number"]),
        "COMMENTS_API": s["url"] + "/api/v1/" + ROUTE + "/issues/" + str(pr["number"]) + "/comments",
        "AUTHOR_NETRC": work + "/author.netrc", "REVIEWER_NETRC": work + "/reviewer.netrc",
        "CI_PLAN": work + "/preview.md", "CI_RECEIPT": work + "/receipt", "AWS_ENDPOINT_URL_S3": s["endpoint"],
        "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_DEFAULT_REGION": "us-east-1",
    }
    fs.mkdir(work + "/demo")
    run(["cp", "-R", root + "/demo/casts", work + "/demo/casts"])
    cast_path = "/website/static/casts/examples/kubernetes-operator/reviewed-apply.cast"
    fs.mkdir(work + "/website/static/casts/examples/kubernetes-operator", parents=True)
    atmos.run(["./scripts/casts/kubernetes-operator.star"], working_directory=work + "/demo/casts", env=recording_env, output="stream")
    run(["cp", work + cast_path, root + cast_path])

prepare_lab()
