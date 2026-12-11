# Run from the repository root: go run . ./operator/tests/flux.star
load("cluster.star", "aws", "check", "fixture", "flux_emulators", "kubectl", "prepare_fixtures", "resource", "run", "until")
load("review.star", "api", "commit", "git", "operator", "output_message", "propose", "review_and_merge")

def start_planner(root, s, image):
    # Register the runner only for this repository. Jobs execute in this Pod.
    repo = "repos/author/source"
    api(s, repo, "PATCH", {"has_actions": True})
    registration = api(s, repo + "/actions/runners/registration-token", "POST").data["token"]
    secret = {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "planner-registration"}, "stringData": {"token": registration}}
    token = api(s, "users/author/tokens", "POST", {"name": "plan-comment", "scopes": ["write:issue", "read:repository"]}).data["sha1"]
    api(s, repo + "/actions/secrets/PLAN_COMMENT_TOKEN", "PUT", {"data": token})
    server = s["source"].split("/author/")[0]
    config = {"runner": {"envs": {"COMMENT_URL": server + "/api/v1/" + repo + "/issues"}}}
    project = {"base_path": ".", "plugins": {"cache_dir": "/tools/cache", "packages": {},
               "policy": {"offline": True}, "discovery": {"default_registry": False}}}
    account = "/var/run/secrets/kubernetes.io/serviceaccount/"
    kubeconfig = {"apiVersion": "v1", "kind": "Config", "current-context": "planner",
                  "contexts": [{"name": "planner", "context": {"cluster": "cluster", "user": "planner"}}],
                  "clusters": [{"name": "cluster", "cluster": {"server": "https://kubernetes.default.svc",
                                "certificate-authority": account + "ca.crt"}}],
                  "users": [{"name": "planner", "user": {"tokenFile": account + "token"}}]}
    scripts = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "planner-scripts"},
               "data": {"atmos.yaml": json.encode(project), "kubeconfig": json.encode(kubeconfig),
                        "plan.star": fs.read_file(root + "/operator/tests/gitea/plan.star"), "runner.yaml": json.encode(config)}}
    planner = fs.read_file(root + "/operator/tests/gitea/planner.yaml.in").replace("OPERATOR_IMAGE", image).replace("GIT_URL", server)
    fixture(s["work"], "gitea-planner", "\n---\n".join([json.encode(secret), json.encode(scripts), planner]))
    kubectl(["wait", "pod/gitea-planner", "--for=condition=Ready", "--timeout=2m"])

def gitea_preview(s, sha, pr):
    repo = "repos/author/source"
    def completed():
        for job in api(s, repo + "/actions/runs?limit=30").data["workflow_runs"]:
            if job["event"] == "pull_request" and job["head_sha"] == sha and job["status"] == "completed":
                if job["conclusion"] != "success":
                    jobs = api(s, repo + "/actions/runs/{}/jobs".format(job["id"])).data["jobs"]
                    for step in jobs:
                        logs = api(s, repo + "/actions/jobs/{}/logs".format(step["id"]), check=False)
                        fs.write_file(s["work"] + "/job-{}.log".format(step["id"]), logs.stdout)
                    fail("Gitea plan workflow failed. See job logs under " + s["work"])
                fs.write_file(s["work"] + "/action-" + str(pr) + ".json", json.encode({"pr": pr, "sha": sha, "run": job["id"], "conclusion": job["conclusion"]}))
                return True
        return False
    until("the PR-triggered Gitea plan workflow for " + sha, completed)
    comments = api(s, repo + "/issues/{}/comments".format(pr)).data
    plans = [c["body"] for c in comments if "Revision: " + sha in c["body"] and "terraform_data.demo" in c["body"] and "Plan: plan-" in c["body"]]
    check(len(plans) == 1, "Expected one plan comment for the PR head")
    fs.write_file(s["work"] + "/pr-" + str(pr) + ".md", plans[0])
    review_kubernetes(s, sha, pr)

def marker_version():
    return kubectl(["get", "cm", "operator-release-marker", "--ignore-not-found", "-o", "jsonpath={.metadata.resourceVersion}"]).stdout.strip()

def review_kubernetes(s, sha, pr):
    # An empty version proves that preview of the first release created no
    # ConfigMap. An existing version must survive preview of the replacement.
    before = marker_version()
    summary = s["work"] + "/kubernetes-pr-" + str(pr) + ".md"
    plan = operator(["plan", "--kind", "kubernetes", "--service-account", "demo-manifests",
                     "demo", sha, "local", "release-marker"], env={"GITHUB_STEP_SUMMARY": summary}).stdout.strip()
    check(regex.search("^plan-[a-f0-9]{64}$", plan), "Missing Kubernetes preview ID")
    check(before == marker_version(), "Kubernetes preview changed the live ConfigMap")
    body = fs.read_file(summary)
    check("Revision: " + sha in body and "Plan: " + plan in body and "operator-release-marker" in body,
          "Kubernetes review lacked the revision, plan ID or ConfigMap diff")
    comment = api(s, "repos/author/source/issues/{}/comments".format(pr), "POST", {"body": body})
    evidence = {"head": sha, "plan": plan, "comment": comment.data["id"], "liveConfigMapVersion": before}
    fs.write_file(s["work"] + "/kubernetes-preview-" + sha + ".json", json.encode(evidence))

def reviewed_delivery(s):
    head = git(s, ["rev-parse", "HEAD"])
    review_and_merge(s, head, on_pr=gitea_preview)
    return json.decode(fs.read_file(s["work"] + "/kubernetes-preview-" + head + ".json"))

def bootstrap(root, s):
    fixture(s["work"], "flux")
    for name in ["source-controller", "kustomize-controller"]:
        kubectl(["-n", "flux-system", "rollout", "status", "deployment/" + name, "--timeout=4m"])
    url = s["source"].replace("/author/source.git", "/author/deliveries.git")
    source = {"apiVersion": "source.toolkit.fluxcd.io/v1", "kind": "GitRepository",
              "metadata": {"name": "deliveries", "namespace": "flux-system"},
              "spec": {"interval": "10s", "url": url, "ref": {"branch": "main"}}}
    manifests = [json.encode(source)]
    # Include the additional Kubernetes component in the mixed stack's Flux gate.
    for raw in fs.read_file(root + "/operator/flux/kustomizations.yaml").split("\n---\n"):
        obj = yaml.decode(raw)
        if obj["metadata"]["name"] == "infrastructure":
            obj["spec"]["healthChecks"].append({"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent",
                                                "name": "release-marker", "namespace": "default"})
        manifests.append(json.encode(obj))
    fixture(s["work"], "flux-sync", "\n---\n".join(manifests))

def delivery_repo(s):
    api(s, "user/repos", "POST", {"name": "deliveries", "default_branch": "main", "private": False})
    d = dict(s)
    d["checkout"] = s["work"] + "/deliveries"
    for directory in ["infra", "workload"]:
        fs.mkdir(d["checkout"] + "/" + directory, parents=True)
    git(d, ["init", "-qb", "main"])
    git(d, ["remote", "add", "origin", s["url"] + "/author/deliveries.git"])
    return d

def publish(root, d, revision, release):
    # Pin the infrastructure SHA in Git. Flux can then distinguish an old Ready from
    # a completed run for the new source without needing a self-referential commit.
    docs = fs.read_file(root + "/operator/demo/resources.yaml.in").replace("REPOSITORY_URL", d["source"]).split("\n---\n")
    components = [yaml.decode(raw) for raw in docs]
    components.append({
        "apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "metadata": {"name": "release-marker"},
        "spec": {"repositoryRef": {"name": "demo"}, "kind": "kubernetes", "component": "release-marker",
                 "stack": "local", "approvePlan": "reviewed", "serviceAccountName": "demo-manifests"},
    })
    for obj in components:
        obj["metadata"].pop("annotations", None)
        if obj["kind"] == "AtmosComponent":
            obj["spec"]["revision"] = revision
        fs.write_file(d["checkout"] + "/infra/" + obj["kind"] + "-" + obj["metadata"]["name"] + ".yaml", json.encode(obj), overwrite=True)
    name = "dependent"
    labels = {"app": name, "release": release}
    path = d["checkout"] + "/workload/"
    page = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "page-" + release}, "data": {"index.html": release}}
    fs.write_file(path + "page.yaml", json.encode(page), overwrite=True)
    container = {"name": "web", "image": "nginx:1.27", "readinessProbe": {"httpGet": {"path": "/", "port": 80}},
                 "volumeMounts": [{"name": "page", "mountPath": "/usr/share/nginx/html", "readOnly": True}]}
    pod = {"metadata": {"labels": labels}, "spec": {"containers": [container], "volumes": [{"name": "page", "configMap": {"name": "page-" + release}}]}}
    service = {"apiVersion": "v1", "kind": "Service", "metadata": {"name": name},
               "spec": {"selector": {"app": name}, "ports": [{"name": "http", "port": 80, "targetPort": 80}]}}
    fs.write_file(path + "service.yaml", json.encode(service), overwrite=True)
    obj = {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": name},
           "spec": {"replicas": 1, "selector": {"matchLabels": {"app": name}}, "template": pod}}
    fs.write_file(d["checkout"] + "/workload/dependent.yaml", json.encode(obj), overwrite=True)
    commit(d, "Deploy " + release + " with infrastructure " + revision)
    return git(d, ["rev-parse", "HEAD"])

def condition(obj, kind="Ready"):
    for cond in obj.get("status", {}).get("conditions", []):
        if cond["type"] == kind:
            return cond
    return {}

def flux(name):
    return resource("kustomization.kustomize.toolkit.fluxcd.io", name, "flux-system")

def ready_releases(expected=None):
    pods = kubectl(["--request-timeout=5s", "get", "pods", "-l", "app=dependent", "-o", "json"]).data["items"]
    releases = [p["metadata"]["labels"]["release"] for p in pods if condition(p).get("status") == "True" and not p["metadata"].get("deletionTimestamp")]
    return releases if expected == None or releases == [expected] else None

def capture(s, release, revision, delivery):
    source = resource("gitrepository.source.toolkit.fluxcd.io", "deliveries", "flux-system")
    infra, workload = flux("infrastructure"), flux("workload")
    component = resource("atmoscomponent", "example")
    native = resource("atmoscomponent", "release-marker")
    stack = resource("atmosstack", "local")
    marker = resource("configmap", "operator-release-marker")
    deploy = resource("deployment", "dependent")
    check(source["status"]["artifact"]["revision"].endswith(":" + delivery), "Flux did not fetch the expected Gitea commit")
    status = component["status"]
    check(status["observedGeneration"] == component["metadata"]["generation"] and status["observedRevision"] == revision, "Stale operator result")
    check(native["spec"]["revision"] == revision and native["status"]["observedRevision"] == revision and
          condition(native)["observedGeneration"] == native["metadata"]["generation"], "Stale Kubernetes component result")
    check(stack["status"]["components"] == 3 and condition(stack)["observedGeneration"] == stack["metadata"]["generation"], "Stale mixed stack result")
    proxy = ["--request-timeout=3s", "get", "--raw", "/api/v1/namespaces/default/services/http:dependent:http/proxy/"]
    expected = {"reviewed": "first", "recovered": "third"}.get(release)
    if expected:
        until("Service to serve " + expected, lambda: kubectl(proxy, check=False).stdout.strip() == expected)
    served = kubectl(proxy).stdout.strip()
    running = until("ready Pods for " + expected, lambda: ready_releases(expected)) if expected else ready_releases()
    result = {"stage": release, "httpResponse": served, "sourceSHA": revision, "deliverySHA": delivery, "fluxArtifact": source["status"]["artifact"]["revision"],
              "kubernetes": condition(native)["reason"], "kubernetesPlan": native["status"].get("plan"),
              "kubernetesGeneration": native["metadata"]["generation"],
              "configMapRelease": marker["data"]["release"], "configMapVersion": marker["metadata"]["resourceVersion"],
              "stack": condition(stack)["reason"], "stackReady": stack["status"].get("ready", 0),
              "operator": condition(component)["reason"], "planID": status.get("plan"), "infrastructure": condition(infra)["reason"],
              "workload": condition(workload)["reason"], "lastAppliedWorkload": workload["status"]["lastAppliedRevision"],
              "terraformOutput": output_message(), "deploymentGeneration": deploy["metadata"]["generation"], "readyPods": running}
    fs.write_file(s["work"] + "/" + release + ".json", json.encode(result))
    print(json.encode(result))
    return result

def applied(delivery):
    for k in ["infrastructure", "workload"]:
        obj = flux(k)
        if condition(obj).get("status") != "True" or not obj.get("status", {}).get("lastAppliedRevision", "").endswith(":" + delivery):
            return False
    stack = resource("atmosstack", "local")
    return condition(stack).get("reason") == "ComponentsReady" and stack.get("status", {}).get("ready") == 3

def delivery_status():
    # Print only reconciliation fields. The runner Pod environment and the
    # fixture namespace also contain credentials that must stay out of CI logs.
    for namespace, kinds, columns in [
        ("flux-system", "kustomizations.kustomize.toolkit.fluxcd.io", "ATTEMPTED:.status.lastAttemptedRevision,APPLIED:.status.lastAppliedRevision"),
        ("default", "atmoscomponents", "GENERATION:.metadata.generation,DESIRED:.spec.revision,OBSERVED:.status.observedRevision,RUN:.status.runReason"),
        ("default", "atmosstacks", "GENERATION:.metadata.generation,READY:.status.ready,COMPONENTS:.status.components"),
    ]:
        result = kubectl(["--request-timeout=5s", "-n", namespace, "get", kinds, "-o",
                          "custom-columns=NAME:.metadata.name," + columns + ",CONDITIONS:.status.conditions[*].reason"], check=False)
        print(kinds + "\n" + result.stdout + result.stderr)

def held(revision, delivery):
    infra = flux("infrastructure")
    example = resource("atmoscomponent", "example")["status"]
    native = resource("atmoscomponent", "release-marker")
    stack = resource("atmosstack", "local")
    return (native.get("status", {}).get("observedRevision") == revision and condition(native).get("reason") == "RunnerFailed" and
            condition(stack).get("reason") == "ComponentsPending" and
            example.get("observedRevision") == revision and example.get("runReason") == "PlanMismatch" and
            infra.get("status", {}).get("lastAttemptedRevision", "").endswith(":" + delivery) and
            condition(infra).get("reason") == "HealthCheckFailed" and condition(flux("workload")).get("reason") == "DependencyNotReady")

def main():
    root = run(["git", "rev-parse", "--show-toplevel"]).stdout.strip()
    fs.mkdir(root + "/.context", parents=True)
    work = fs.mkdtemp(prefix="operator-flux-", dir=root + "/.context")
    print("Flux acceptance evidence: " + work)
    prepare_fixtures(root, work)
    s, image, ip = flux_emulators(root, work)
    operator(["install", "--image", image])
    repo = propose(root, s, ip, workflow=fs.read_file(root + "/operator/tests/gitea/plan.yaml"))
    start_planner(root, s, image)
    first_review = reviewed_delivery(s)
    revision = git(s, ["rev-parse", "HEAD"])
    d = delivery_repo(s)
    first = publish(root, d, revision, "first")
    bootstrap(root, s)
    until("both Flux Kustomizations to apply the reviewed delivery", lambda: applied(first), on_timeout=delivery_status)
    initial = capture(s, "reviewed", revision, first)
    check(initial["kubernetesPlan"] == first_review["plan"] and first_review["liveConfigMapVersion"] == "",
          "Initial Kubernetes apply did not match the PR preview")
    check(initial["kubernetes"] == "Applied" and initial["configMapRelease"] == "first" and initial["stackReady"] == 3, "Kubernetes component or mixed stack not ready")
    check(initial["operator"] == "Applied" and initial["terraformOutput"] == "Hello from Atmos" and initial["readyPods"] == ["first"] and initial["httpResponse"] == "first", "Reviewed release was not running")
    check(aws(s["endpoint"], ["ssm", "get-parameter", "--name", "/atmos/pr5/floci/operator/seed"]).data["Parameter"]["Value"] == "ready", "Missing Terraform seed")
    stack = repo + "/stacks/deploy/local.yaml"
    fs.write_file(stack, fs.read_file(stack).replace("Hello from Atmos", "Unreviewed change"), overwrite=True)
    marker = repo + "/components/kubernetes/release-marker/configmap.yaml"
    fs.write_file(marker, fs.read_file(marker).replace("release: first", "release: second"), overwrite=True)
    commit(s, "Change infrastructure and its dependent ConfigMap without a new plan review")
    revision = git(s, ["rev-parse", "HEAD"])
    second = publish(root, d, revision, "second")
    until("Flux to report the missing review and block its dependent", lambda: held(revision, second), on_timeout=delivery_status)
    blocked = capture(s, "unreviewed", revision, second)
    check(blocked["kubernetesGeneration"] > initial["kubernetesGeneration"] and
          blocked["configMapRelease"] == "first" and blocked["configMapVersion"] == initial["configMapVersion"] and
          blocked["stackReady"] < 3, "Kubernetes dependency applied despite the unreviewed Terraform change")
    check(blocked["lastAppliedWorkload"] == initial["lastAppliedWorkload"] and blocked["deploymentGeneration"] == initial["deploymentGeneration"] and
          blocked["readyPods"] == ["first"] and blocked["httpResponse"] == "first" and blocked["terraformOutput"] == initial["terraformOutput"], "Unreviewed release escaped the gate")
    git(s, ["checkout", "-B", "feature"])
    fs.write_file(stack, fs.read_file(stack).replace("Unreviewed change", "Reviewed replacement"), overwrite=True)
    fs.write_file(marker, fs.read_file(marker).replace("release: second", "release: third"), overwrite=True)
    commit(s, "Propose a reviewed replacement")
    third_review = reviewed_delivery(s)
    revision = git(s, ["rev-parse", "HEAD"])
    third = publish(root, d, revision, "third")
    until("Flux to deploy the reviewed replacement", lambda: applied(third), on_timeout=delivery_status)
    final = capture(s, "recovered", revision, third)
    check(final["kubernetesPlan"] == third_review["plan"] and final["kubernetesPlan"] != first_review["plan"] and
          third_review["liveConfigMapVersion"] == initial["configMapVersion"], "Kubernetes recovery did not match the replacement PR preview")
    check(final["kubernetesGeneration"] > blocked["kubernetesGeneration"] and final["kubernetes"] == "Applied" and
          final["configMapRelease"] == "third" and final["configMapVersion"] != initial["configMapVersion"] and
          final["stackReady"] == 3, "Mixed stack failed to recover after review")
    check(final["operator"] == "Applied" and final["terraformOutput"] == "Reviewed replacement" and final["readyPods"] == ["third"] and final["httpResponse"] == "third" and
          final["deploymentGeneration"] == initial["deploymentGeneration"] + 1, "Expected precisely one workload upgrade after review")
    kubectl(["wait", "pod/irsa-check", "--for=jsonpath={.status.phase}=Succeeded", "--timeout=30s"])
    print("Verified reviewed deployment, unreviewed hold, and reviewed recovery with Flux.")

main()
