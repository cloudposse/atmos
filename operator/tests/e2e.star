# From the repository root: go run . ./operator/tests/e2e.star
load("cluster.star", "BUCKET", "aws", "check", "cluster_up", "kubectl", "resource", "run", "services_up", "until")

load("review.star", "commit", "dependent", "git", "operator", "output_message", "plan", "propose", "review_and_merge")
MARKER = "/atmos/pr5/floci/operator/seed"

def install(image, work):
    args = ["install", "--image", image]
    preview = operator(args + ["--diff"], check=False)
    fs.write_file(work + "/new-install.diff", preview.stdout)
    check(preview.exit_code == 1 and preview.stdout, "Expected a diff for a new install")
    check(not kubectl(["get", "deploy", "atmos-operator", "--ignore-not-found", "-o", "name"]).stdout, "Dry run installed the operator")
    operator(args)
    kubectl(["label", "deploy", "atmos-operator", "app.kubernetes.io/version=0.0.0-test", "--overwrite"])
    installed = operator(args)
    check(regex.search("already installed.*0.0.0-test", installed.stdout), "Install did not report the installed version")
    preview = operator(args + ["--upgrade", "--diff"], check=False)
    fs.write_file(work + "/upgrade.diff", preview.stdout)
    check(preview.exit_code == 1, "Expected an upgrade diff")
    labels = resource("deploy", "atmos-operator")["metadata"]["labels"]
    check(labels["app.kubernetes.io/version"] == "0.0.0-test", "Upgrade diff changed the deployment")
    operator(args + ["--upgrade"])
    operator(args + ["--diff"])

def install_argo(root):
    kubectl(["apply", "-f", root + "/operator/demo/rbac.yaml"])
    kubectl(["create", "namespace", "argocd"])
    kubectl(["-n", "argocd", "apply", "--server-side", "-f", "https://raw.githubusercontent.com/argoproj/argo-cd/v3.2.3/manifests/install.yaml"])
    for obj in ["deployment/argocd-repo-server", "statefulset/argocd-application-controller"]:
        kubectl(["-n", "argocd", "rollout", "status", obj, "--timeout=4m"])
    kubectl(["-n", "argocd", "patch", "cm", "argocd-cm", "--patch-file", root + "/operator/argocd/health.yaml"])

def synced(revision, phase):
    state = resource("app", "atmos-example", "argocd").get("status", {}).get("operationState", {})
    return state.get("phase") == phase and state.get("syncResult", {}).get("revision") == revision

def sync_waves(root, repo, s):
    app = fs.read_file(root + "/operator/argocd/application.yaml.in").replace("DELIVERY_REPO", s["source"])
    kubectl(["apply", "-f", "-"], stdin=app)
    revision = git(s, ["rev-parse", "HEAD"])
    until("Argo to deploy the reviewed merge", lambda: synced(revision, "Succeeded"))
    check(resource("cm", "dependent")["data"]["release"] == "first", "Argo did not release the dependent")
    check(output_message() == "Hello from Atmos", "Expected the reviewed Terraform output")
    check(aws(s["endpoint"], ["ssm", "get-parameter", "--name", MARKER]).data["Parameter"]["Value"] == "ready", "Missing seed parameter")
    seed = resource("atmoscomponent", "seed")["status"]
    example = resource("atmoscomponent", "example")
    check(seed["observedRevision"] == revision and seed["finishedAt"] <= example["status"]["finishedAt"], "Dependency order or revision was wrong")
    generation = example["metadata"]["generation"]
    stack = repo + "/stacks/deploy/local.yaml"
    fs.write_file(stack, fs.read_file(stack).replace("Hello from Atmos", "Changed after review"), overwrite=True)
    dependent(repo, "second")
    commit(s, "Change the infrastructure and dependent without a new review")
    revision = git(s, ["rev-parse", "HEAD"])
    kubectl(["-n", "argocd", "annotate", "app", "atmos-example", "argocd.argoproj.io/refresh=hard", "--overwrite"])
    until("Argo to reject the unreviewed commit", lambda: synced(revision, "Failed"))
    example = resource("atmoscomponent", "example")
    check(example["metadata"]["generation"] == generation and example["status"]["observedSyncRevision"] == revision, "Stale Argo readiness")
    check(example["status"]["runReason"] == "PlanMismatch" and resource("cm", "dependent")["data"]["release"] == "first", "Failed sync released the dependent")
    kubectl(["-n", "argocd", "delete", "app", "atmos-example"])

def reconcile(reason, reviewed):
    operator(["reconcile", "example"])
    def finished():
        obj = resource("atmoscomponent", "example")
        status = obj["status"]
        return (status.get("finishedGeneration") == obj["metadata"]["generation"] and status.get("runReason") == reason and
                (reason == "RunnerFailed" or status.get("plan") == reviewed))
    until("example to report " + reason, finished)

def stored_plans(s, old_tree):
    revision = git(s, ["rev-parse", "HEAD"])
    tree = git(s, ["rev-parse", "HEAD^{tree}"])
    reviewed = plan(revision)
    def replace_artifact(suffix):
        key = "local/example/"
        aws(s["endpoint"], ["s3api", "copy-object", "--bucket", BUCKET, "--key", key + tree + suffix,
                            "--copy-source", BUCKET + "/" + key + old_tree + suffix])
    replace_artifact(".tfplan.tar")
    reconcile("RunnerFailed", reviewed)
    pod = resource("atmoscomponent", "example")["status"]["finishedRun"]
    check("artifact integrity check failed" in kubectl(["logs", pod]).stdout, "Wrong failure for corrupt plan archive")
    # Both objects now form a valid older bundle, while the fresh plan still matches its receipt.
    replace_artifact(".tfplan.tar.metadata.json")
    reconcile("PlanMismatch", reviewed)
    check(output_message() == "Hello from Atmos", "Mismatched stored plan changed outputs")
    check(plan(revision) == reviewed, "Restored plan has a different receipt")
    reconcile("Applied", reviewed)
    check(output_message() == "Changed after review", "Restored artifact was not applied")
    operator(["delete", "example"])

def seed_ready(reason, revision):
    obj = resource("atmoscomponent", "seed")
    status = obj["status"]
    return (status.get("observedGeneration") == obj["metadata"]["generation"] and status.get("observedSyncRevision") == "" and
            status.get("observedRevision") == revision and any([c["type"] == "Ready" and c["reason"] == reason for c in status["conditions"]]))

def lifecycle(s):
    revision = git(s, ["rev-parse", "HEAD"])
    kubectl(["patch", "atmosrepository", "demo", "--type=merge", "-p", json.encode({"spec": {"ref": {"branch": "main"}, "interval": "5s"}})])
    patch = {"metadata": {"annotations": {"atmos.tools/sync-revision": None}}, "spec": {"approvePlan": ""}}
    kubectl(["patch", "atmoscomponent", "seed", "--type=merge", "-p", json.encode(patch)])
    until("pending CLI approval", lambda: seed_ready("PendingApproval", revision))
    check("plan-" in operator(["get", "local/seed"]).stdout, "Missing pending plan ID")
    operator(["approve", "local/seed"])
    until("approved plan", lambda: seed_ready("Applied", revision))
    operator(["suspend", "--stack", "local"])
    kubectl(["wait", "atmoscomponent/seed", "--for=jsonpath={.status.conditions[0].reason}=StackSuspended", "--timeout=45s"])
    operator(["resume", "--stack", "local"])
    until("resumed stack", lambda: seed_ready("Applied", revision))
    operator(["delete", "seed"])
    params = aws(s["endpoint"], ["ssm", "describe-parameters"]).data["Parameters"]
    check(all([p["Name"] != MARKER for p in params]), "Seed SSM parameter survived destroy")
    states = kubectl(["get", "secrets", "-l", "tfstate=true", "-o", "json"]).data["items"]
    states = [item["data"]["tfstate"] for item in states if item.get("data", {}).get("tfstate")]
    check(states, "Missing Terraform state snapshots")
    for state in states:
        snapshot = s["work"] + "/snapshot.gz"
        run(["openssl", "base64", "-d", "-A", "-out", snapshot], stdin=state)
        check(not run(["gzip", "-dc", snapshot]).data["resources"], "State still contains managed resources")
        fs.remove(snapshot)
    kubectl(["wait", "pod/irsa-check", "--for=jsonpath={.status.phase}=Succeeded", "--timeout=30s"])
    operator(["uninstall"])
    check(not kubectl(["get", "deploy", "atmos-operator", "--ignore-not-found", "-o", "name"]).stdout, "Uninstall left the controller")
    kubectl(["get", "crd", "atmoscomponents.atmos.tools"])

def main():
    root = run(["git", "rev-parse", "--show-toplevel"]).stdout.strip()
    fs.mkdir(root + "/.context", parents=True)
    work = fs.mkdtemp(prefix="operator-e2e-", dir=root + "/.context")
    print("Operator acceptance diagnostics: " + work)
    cluster = cluster_up(root, work)
    install(cluster["image"], work)
    install_argo(root)
    s = services_up(root, work, cluster)
    repo = propose(root, s, cluster["ip"])
    old_tree = review_and_merge(s, git(s, ["rev-parse", "HEAD"]))
    sync_waves(root, repo, s)
    stored_plans(s, old_tree)
    lifecycle(s)
    print("Verified install, PR review, Argo sync waves, stored plans, IRSA, approval, destroy and uninstall.")

main()
