# From the repository root: go run . ./operator/tests/e2e.star
load("cluster.star", "BUCKET", "aws", "check", "cluster_up", "fixture", "kubectl", "prepare_fixtures", "resource", "run", "services_up", "until")

load("review.star", "commit", "dependent", "git", "operator", "output_message", "plan", "propose", "review_and_merge")
MARKER = "/atmos/pr5/floci/operator/seed"

def install(image, work):
    # Resolve kubeconfig paths in the calling project, which is separate from the plugin cache.
    broken = operator(["--kubeconfig", "missing-config", "install", "--diff"], check=False)
    check(broken.exit_code == 2 and "missing-config" in broken.stderr, "Failed kubeconfig lookup must exit 2")
    args = ["--kubeconfig", "../kubeconfig", "install", "--image", image]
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

def check_namespace_policy(root, work, image):
    # Run the documented overlay with the image built from this checkout.
    directory = work + "/bootstrap/components/kubernetes/policy-controller"
    run(["cp", "-R", root + "/operator/demo/namespace-policy", directory])
    run(["cp", "-R", root + "/operator/config", directory + "/config"])
    path = directory + "/kustomization.yaml"
    overlay = yaml.decode(fs.read_file(path))
    overlay["resources"] = ["config"]
    overlay["images"] = [{"name": "ghcr.io/cloudposse/atmos-operator", "newName": image.split(":")[0], "newTag": image.split(":")[1]}]
    fs.write_file(path, json.encode(overlay), overwrite=True)
    fixture(work, "policy-controller")
    kubectl(["rollout", "status", "deploy/atmos-operator", "--timeout=2m"])
    repository = {"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosRepository", "metadata": {"name": "policy-test"},
                  "spec": {"url": "https://example.org/unused.git"}}
    fixture(work, "policy-repository", json.encode(repository))
    revision = "a" * 40
    component = {"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "metadata": {"name": "wrong-namespace"},
                 "spec": {"repositoryRef": {"name": "policy-test"}, "kind": "helm", "component": "network", "stack": "payments-prod",
                          "approvePlan": "auto", "revision": revision}}
    fixture(work, "policy-component", json.encode(component))
    kubectl(["wait", "atmoscomponent/wrong-namespace", "--for=jsonpath={.status.conditions[0].reason}=PolicyDenied", "--timeout=45s"])
    denied = resource("atmoscomponent", "wrong-namespace")
    uid = denied["metadata"]["uid"]
    check(denied["status"]["observedRevision"] == revision, "Denial did not identify the requested revision")
    check(not kubectl(["get", "pods", "-l", "atmos.tools/component-uid=" + uid, "-o", "name"]).stdout, "Denied apply created a runner")
    preview = operator(["branch-plan", "policy-test", revision, "payments-prod", "network"], check=False)
    check(preview.exit_code != 0 and "payments/require-namespace" in preview.stderr, "Branch preview did not report the namespace denial")
    check(not kubectl(["get", "pods", "-l", "atmos.tools/component-uid", "-o", "name"]).stdout, "Denied preview created a runner")

def install_argo(root, work):
    fixture(work, "runner-rbac", fs.read_file(root + "/operator/demo/rbac.yaml"))
    fixture(work, "argocd")
    for obj in ["deployment/argocd-repo-server", "statefulset/argocd-application-controller"]:
        kubectl(["-n", "argocd", "rollout", "status", obj, "--timeout=4m"])

def synced(revision, phase):
    state = resource("app", "atmos-example", "argocd").get("status", {}).get("operationState", {})
    return state.get("phase") == phase and state.get("syncResult", {}).get("revision") == revision

def sync_waves(root, repo, s):
    app = fs.read_file(root + "/operator/argocd/application.yaml.in").replace("DELIVERY_REPO", s["source"])
    fixture(s["work"], "argo-application", app)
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
    fixture(s["work"], "argo-application", action="delete")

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

def disabled_helm_teardown(repo, s):
    git(s, ["checkout", "-qb", "helm-teardown"])
    name = "helm-teardown"
    chart = repo + "/components/helm/" + name
    fs.mkdir(chart + "/templates", parents=True)
    fs.write_file(chart + "/Chart.yaml", "apiVersion: v2\nname: helm-teardown\nversion: 0.1.0\n")
    fs.write_file(chart + "/templates/marker.yaml", "apiVersion: v1\nkind: Secret\nmetadata: {name: helm-teardown-marker}\n")
    stack = repo + "/stacks/deploy/helm-teardown.yaml"
    component = {"chart": ".", "namespace": "default", "create_namespace": False, "metadata": {"enabled": True}}
    definition = {"vars": {"stage": name}, "components": {"helm": {name: component}}}
    fs.write_file(stack, json.encode(definition))
    config = yaml.decode(fs.read_file(repo + "/atmos.yaml"))
    config["components"]["helm"] = {"base_path": "components/helm"}
    fs.write_file(repo + "/atmos.yaml", json.encode(config), overwrite=True)
    commit(s, "Deploy a Helm release")
    applied = git(s, ["rev-parse", "HEAD"])

    spec = {"repositoryRef": {"name": "demo"}, "component": name, "kind": "helm", "stack": name, "revision": applied,
            "approvePlan": "auto", "destroyResourcesOnDeletion": True, "serviceAccountName": "demo-runner"}
    obj = {"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "metadata": {"name": name}, "spec": spec}
    fixture(s["work"], name, json.encode(obj))
    until("the enabled Helm release to apply", lambda: resource("atmoscomponent", name).get("status", {}).get("runReason") == "Applied")
    marker = ["get", "secret", "helm-teardown-marker", "--ignore-not-found", "-o", "name"]
    check(kubectl(marker).stdout, "Helm did not create the release marker")

    component["metadata"]["enabled"] = False
    fs.write_file(stack, json.encode(definition), overwrite=True)
    commit(s, "Disable the deployed Helm component")
    spec["revision"] = git(s, ["rev-parse", "HEAD"])
    fs.write_file(s["work"] + "/bootstrap/components/kubernetes/" + name + "/manifest.yaml", json.encode(obj), overwrite=True)
    fixture(s["work"], name)
    until("the disabled revision to report Skipped", lambda: resource("atmoscomponent", name)["status"].get("runReason") == "Skipped")
    status = resource("atmoscomponent", name)["status"]
    check(status["observedRevision"] == spec["revision"] and status["appliedSpec"]["revision"] == applied,
          "The disabled revision replaced the deployed checkout")
    check(kubectl(marker).stdout, "Disabling the component removed its deployed release")
    operator(["delete", name])
    check(not kubectl(marker).stdout, "Helm teardown left the deployed release behind")
    git(s, ["checkout", "-q", "main"])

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
    prepare_fixtures(root, work)
    cluster = cluster_up(root, work)
    install(cluster["image"], work)
    check_namespace_policy(root, work, cluster["image"])
    install_argo(root, work)
    s = services_up(root, work, cluster)
    repo = propose(root, s, cluster["ip"])
    old_tree = review_and_merge(s, git(s, ["rev-parse", "HEAD"]))
    sync_waves(root, repo, s)
    stored_plans(s, old_tree)
    disabled_helm_teardown(repo, s)
    lifecycle(s)
    print("Verified install, PR review, Argo sync waves, stored plans, IRSA, approval, disabled Helm teardown, destroy and uninstall.")

main()
