# Disposable K3s, Gitea and Floci fixtures for the operator acceptance test.
BUCKET = "operator-reviewed-plans"

def check(ok, description):
    if not ok:
        fail(description)

def run(argv, **options):
    return exec.run(argv, output="capture", **options)

def kubectl(args, **options):
    return run(["kubectl"] + args, **options)

def prepare_fixtures(root, work):
    project = work + "/bootstrap"
    run(["cp", "-R", root + "/operator/tests/bootstrap", project])
    defer(fs.remove, project, recursive=True)
    fs.mkdir(project + "/components/kubernetes", parents=True)
    run(["cp", "-R", root + "/operator/argocd", project + "/components/kubernetes/argocd"])

def fixture(work, name, manifests=None, action="apply"):
    project = work + "/bootstrap"
    if manifests != None:
        directory = project + "/components/kubernetes/" + name
        fs.mkdir(directory, parents=True)
        fs.write_file(directory + "/manifest.yaml", manifests, mode=0o600)
    return atmos.run(["kubernetes", action, name, "-s", "test"], working_directory=project, output="capture")

def prepare_diagnostic_runners(work, image):
    # Two owned Pods emit distinguishable lines while a same-named component
    # in another namespace emits its own. Neither namespace runs a controller.
    namespaces = ["operator-diagnostics", "operator-neighbor"]
    targets, pods = [], []
    for ns in namespaces:
        targets.append({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": ns}})
        targets.append({"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "metadata": {"name": "probe", "namespace": ns},
                        "spec": {"repositoryRef": {"name": "unused"}, "stack": "test", "component": "probe", "kind": "terraform", "suspend": True}})
    fixture(work, "diagnostic-target", "\n---\n".join([json.encode(o) for o in targets]))
    for ns in namespaces:
        owner = {"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "name": "probe", "controller": True,
                 "uid": resource("atmoscomponent", "probe", ns)["metadata"]["uid"]}
        for name in (["diagnostic-run", "diagnostic-peer"] if ns == namespaces[0] else ["neighbor-run"]):
            pods.append({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "namespace": ns, "ownerReferences": [owner],
                         "labels": {"atmos.tools/component-uid": owner["uid"]}}, "spec": {"restartPolicy": "Never",
                         "containers": [{"name": "runner", "image": image, "imagePullPolicy": "Never",
                                         "command": ["/bin/sh", "-c", 'echo diagnostic-ready "$HOSTNAME"; sleep 600']}]}})
    fixture(work, "diagnostic-runner", "\n---\n".join([json.encode(p) for p in pods]))
    for p in pods:
        kubectl(["-n", p["metadata"]["namespace"], "wait", "pod/" + p["metadata"]["name"], "--for=condition=Ready", "--timeout=1m"])

def resource(kind, name, namespace="default"):
    return kubectl(["-n", namespace, "get", kind, name, "-o", "json"]).data

def until(description, ready, on_timeout=None):
    for _ in range(120):
        value = ready()
        if value:
            return value
        run(["sleep", "2"])
    if on_timeout:
        on_timeout()
    fail("Timed out waiting for " + description)

def _diagnostics(work):
    if not fs.exists(work + "/kubeconfig"):
        return
    snapshot = kubectl(["get", "atmoscomponents,pods", "-o", "yaml", "--request-timeout=2s"], check=False)
    fs.write_file(work + "/resources.yaml", snapshot.stdout + snapshot.stderr)
    if snapshot.exit_code != 0:
        return
    pods = kubectl(["get", "pods", "-l", "atmos.tools/component-uid", "-o", "name", "--request-timeout=2s"], check=False)
    for target in pods.stdout.splitlines()[:2] + ["pod/irsa-check", "deployment/atmos-operator"]:
        logs = kubectl(["logs", target, "--tail=100", "--pod-running-timeout=1s", "--request-timeout=1s"], check=False)
        fs.write_file(work + "/" + target.split("/")[-1] + ".log", logs.stdout + logs.stderr)

def _remove_container(name):
    run(["docker", "rm", "-fv", name])

def _start_container(name, args):
    run(["docker", "run", "-d", "--name", name] + args)
    defer(_remove_container, name)

def _port(cluster, port):
    return run(["docker", "port", cluster, port]).stdout.strip()

def _operator_package(root, work, directory, arch):
    source = work + "/package"
    consumer = work + "/operator-client"
    fs.mkdir(source)
    fs.mkdir(consumer)
    defer(fs.remove, source, recursive=True)
    defer(fs.remove, consumer, recursive=True)
    for path in fs.glob(root + "/plugins/operator/*.go") + [root + "/plugins/operator/go.mod", root + "/plugins/operator/go.sum"]:
        run(["cp", path, source])
    run(["go", "mod", "edit", "-replace", "github.com/cloudposse/atmos=" + root,
         "-replace", "github.com/cloudposse/atmos/sdk=" + root + "/sdk"], working_directory=source)
    host = "/".join(run(["go", "env", "GOOS", "GOARCH"]).stdout.split())
    manifest = yaml.decode(fs.read_file(root + "/plugins/operator/plugin.yaml"))
    targets = manifest["spec"]["platforms"]
    manifest["spec"]["platforms"] = {platform: targets[platform] for platform in [host, "linux/" + arch]}
    fs.write_file(source + "/plugin.yaml", json.encode(manifest))
    layout = directory + "/operator-layout"
    atmos.run(["plugin", "build", source, "--all-platforms"], output="capture")
    # Verify linked modules in each executable before installing the OCI package.
    for target in manifest["spec"]["platforms"].values():
        info = run(["go", "version", "-m", source + "/" + target["executable"]]).stdout
        check("\tdep\tk8s.io/client-go\t" in info, "Missing Kubernetes client build information")
        for module in ["github.com/bearsh/hid", "github.com/xi2/xz"]:
            check("\tdep\t" + module + "\t" not in info, "Operator plugin unexpectedly links " + module)
    atmos.run(["plugin", "pack", source, "--output", layout], output="capture")
    # A disposable offline source exercises OCI installation without claiming an official publisher signature.
    configuration = {"base_path": ".", "plugins": {"cache_dir": consumer + "/cache", "packages": {},
                     "policy": {"offline": True}, "discovery": {"default_registry": False}}}
    fs.write_file(consumer + "/atmos.yaml", json.encode(configuration))
    atmos.run(["plugin", "install", "oci://registry.example.invalid/atmos/operator", "--as", "operator",
               "--version", manifest["metadata"]["version"], "--from-layout", layout], working_directory=consumer, output="capture")
    installed = yaml.decode(fs.read_file(consumer + "/atmos.yaml"))
    installed["plugins"]["packages"]["operator"]["command_environment"] = ["KUBECONFIG", "GITHUB_STEP_SUMMARY"]
    fs.write_file(consumer + "/atmos.yaml", json.encode(installed), overwrite=True)
    atmos.run(["plugin", "install", "--frozen"], working_directory=consumer, output="capture")
    os.setenv("ATMOS_OPERATOR_TEST_PROJECT", consumer)

def configure_instances(project, work, default_namespace, other_namespace):
    # Bind two aliases to the same built OCI release using the ordinary installer.
    path = project + "/atmos.yaml"
    config = yaml.decode(fs.read_file(path))
    package = config["plugins"]["packages"]["operator"]
    atmos.run(["plugin", "install", package["source"], "--as", "operator-bar",
               "--version", package["version"], "--from-layout", work + "/image/operator-layout"],
              working_directory=project, output="capture")
    config = yaml.decode(fs.read_file(path))
    packages = config["plugins"]["packages"]
    packages["operator"]["config"] = {"namespace": default_namespace}
    packages["operator-bar"]["command_environment"] = package["command_environment"]
    packages["operator-bar"]["config"] = {"namespace": other_namespace}
    fs.write_file(path, json.encode(config), overwrite=True)

def _runner_image(root, work, cluster, image, ip):
    directory = work + "/image"
    fs.mkdir(directory)
    defer(fs.remove, directory, recursive=True)
    arch = run(["docker", "version", "--format", "{{.Server.Arch}}"]).stdout.strip()
    fs.mkdir(directory + "/" + arch)
    _operator_package(root, work, directory, arch)
    for binary, package in [("atmos", "."), ("atmos-operator", "./operator/cmd/atmos-operator")]:
        run(["go", "build", "-o", directory + "/" + arch + "/" + binary, package], working_directory=root,
            env={"GOOS": "linux", "GOARCH": arch, "CGO_ENABLED": "0"})
    # Exercise the production image with a test-only S3 endpoint and credentials.
    dockerfile = fs.read_file(root + "/operator/Dockerfile")
    # Terraform verifies the provider download once. Every ephemeral runner then
    # resolves the same provider locally, including during drift checks and retries.
    run(["cp", root + "/tests/fixtures/scenarios/terraform-floci-dag/components/terraform/seed/main.tf", directory + "/seed.tf"])
    fs.write_file(directory + "/terraform.rc", """provider_installation {
  filesystem_mirror { path = "/opt/atmos/providers" }
}
""")
    fs.write_file(directory + "/Dockerfile", dockerfile + """
COPY seed.tf /opt/atmos/seed/main.tf
RUN terraform -chdir=/opt/atmos/seed providers mirror /opt/atmos/providers
COPY terraform.rc /opt/atmos/terraform.rc
ENV TF_CLI_CONFIG_FILE=/opt/atmos/terraform.rc
COPY operator-layout /opt/atmos/operator-layout
ARG FLOCI_ENDPOINT
ENV AWS_ENDPOINT_URL_S3=$FLOCI_ENDPOINT AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_REGION=us-east-1
""")
    run(["docker", "build", "-q", "--build-arg", "FLOCI_ENDPOINT=http://" + ip + ":4566", "-t", image, directory])
    defer(run, ["docker", "image", "rm", image])
    archive = directory + "/runner.tar"
    run(["docker", "save", "-o", archive, image])
    run(["docker", "cp", archive, cluster + ":/tmp/runner.tar"])
    run(["docker", "exec", cluster, "ctr", "images", "import", "/tmp/runner.tar"])
    run(["docker", "exec", cluster, "rm", "/tmp/runner.tar"])
    fs.remove(archive)

def aws(endpoint, args, **options):
    return run(["aws", "--endpoint-url", endpoint] + args,
               env={"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_DEFAULT_REGION": "us-east-1"}, **options)

def _setup_irsa(root, work, ip, endpoint, image):
    aws(endpoint, ["s3api", "create-bucket", "--bucket", BUCKET])
    issuer = kubectl(["get", "--raw", "/.well-known/openid-configuration"]).data["issuer"]
    ca = kubectl(["config", "view", "--raw", "--minify", "-o", "json"]).data["clusters"][0]["cluster"]["certificate-authority-data"]
    pem = run(["openssl", "base64", "-d", "-A"], stdin=ca).stdout
    fingerprint = run(["openssl", "x509", "-noout", "-fingerprint", "-sha1"], stdin=pem).stdout
    thumbprint = fingerprint.strip().split("=")[1].replace(":", "")
    oidc = aws(endpoint, ["iam", "create-open-id-connect-provider", "--url", issuer, "--client-id-list", "sts.amazonaws.com",
                          "--thumbprint-list", thumbprint]).data["OpenIDConnectProviderArn"]
    host = issuer.split("://", 1)[1]
    claims = {host + ":sub": "system:serviceaccount:default:demo-runner", host + ":aud": "sts.amazonaws.com"}
    trust = {"Version": "2012-10-17", "Statement": [{"Effect": "Allow", "Principal": {"Federated": oidc},
             "Action": "sts:AssumeRoleWithWebIdentity", "Condition": {"StringEquals": claims}}]}
    aws(endpoint, ["iam", "create-role", "--role-name", "operator-test", "--assume-role-policy-document", json.encode(trust)])
    pod = fs.read_file(root + "/operator/demo/irsa.yaml.in").replace("FLOCI_URL", "http://" + ip + ":4566").replace("OPERATOR_IMAGE", image)
    fixture(work, "irsa-check", pod)

def cluster_up(root, work):
    name = work.split("/")[-1]
    image = "atmos-operator-e2e:" + name
    os.setenv("KUBECONFIG", work + "/kubeconfig")
    _start_container(name, ["--privileged", "-p", "127.0.0.1::6443", "-p", "127.0.0.1::3000", "-p", "127.0.0.1::4566",
                            "rancher/k3s:v1.34.1-k3s1", "server", "--disable", "traefik", "--disable", "servicelb"])
    # Collect Pod logs before the cluster is removed, even after fail() or cancellation.
    defer(_diagnostics, work)
    path = "/etc/rancher/k3s/k3s.yaml"
    until("K3s kubeconfig", lambda: run(["docker", "exec", name, "test", "-s", path], check=False).exit_code == 0)
    config = run(["docker", "exec", name, "cat", path]).stdout.replace("127.0.0.1:6443", _port(name, "6443"))
    fs.write_file(work + "/kubeconfig", config)
    node = run(["docker", "inspect", "--format", "{{.Config.Hostname}}", name]).stdout.strip()
    until("K3s node registration", lambda: kubectl(["get", "node", node], check=False).exit_code == 0)
    kubectl(["wait", "node", node, "--for=condition=Ready", "--timeout=2m"])
    ip = run(["docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name]).stdout.strip()
    _runner_image(root, work, name, image, ip)
    return {"name": name, "ip": ip, "image": image}

def services_up(root, work, cluster):
    name, ip = cluster["name"], cluster["ip"]
    network = ["--network", "container:" + name]
    _start_container(name + "-floci", network + ["mirror.gcr.io/floci/floci:2.2.0"])
    _start_container(name + "-git", network + ["-e", "GITEA__security__INSTALL_LOCK=true", "-e", "GITEA__database__DB_TYPE=sqlite3",
                                              "-e", "GITEA__server__ROOT_URL=http://" + ip + ":3000/", "gitea/gitea:1.22"])
    endpoint = "http://" + _port(name, "4566")
    url = "http://" + _port(name, "3000")
    until("Gitea", lambda: run(["curl", "--max-time", "4", "-fsS", url + "/api/healthz"], check=False).exit_code == 0)
    until("Floci STS", lambda: aws(endpoint, ["--cli-connect-timeout", "2", "--cli-read-timeout", "3", "sts", "get-caller-identity"], check=False).exit_code == 0)
    _setup_irsa(root, work, ip, endpoint, cluster["image"])
    return git_users(work, name + "-git", url, ip, endpoint)

def git_users(work, container, url, ip, endpoint):
    password = run(["openssl", "rand", "-hex", "18"]).stdout.strip()
    for user in ["author", "reviewer"]:
        run(["docker", "exec", "-u", "git", container, "gitea", "admin", "user", "create", "--username", user,
             "--email", user + "@example.org", "--password", password, "--must-change-password=false", "--config", "/data/gitea/conf/app.ini"])
        fs.write_file(work + "/" + user + ".netrc", "machine 127.0.0.1 login {} password {}\n".format(user, password))
    return {"endpoint": endpoint, "url": url, "work": work, "source": "http://" + ip + ":3000/author/source.git",
            "git_auth": run(["openssl", "base64", "-A"], stdin="author:" + password).stdout.strip()}

def _emulator(project, action, name, stack):
    return atmos.run(["emulator", action, name, "-s", stack], working_directory=project, output="capture")

def flux_emulators(root, work):
    # A unique stack gives every run its own container addresses and dynamic host ports.
    stack = work.split("/")[-1]
    project = work + "/emulators"
    fs.mkdir(project + "/stacks", parents=True)
    fs.write_file(project + "/atmos.yaml", """base_path: .
stacks:
  base_path: stacks
  included_paths: ['*']
  name_template: '{{.vars.stage}}'
""")
    specs = {}
    for name, driver, image in [
        ("kubernetes", "k3s", "rancher/k3s:v1.34.1-k3s1"),
        ("gitserver", "gitea", "gitea/gitea:28.3"),
        ("aws", "floci/aws", "mirror.gcr.io/floci/floci:2.2.0"),
    ]:
        specs[name] = {"driver": driver, "ephemeral": True, "container": {"image": image}}
    # Gitea migrates its disposable SQLite database before serving /api/healthz.
    # Keep those writes on the container's tmpfs during the acceptance run.
    specs["gitserver"]["container"]["env"] = {"GITEA__database__PATH": "/dev/shm/gitea.db"}
    fs.write_file(project + "/stacks/local.yaml", json.encode({"vars": {"stage": stack}, "components": {"emulator": specs}}))
    containers = {}
    for name in ["kubernetes", "gitserver", "aws"]:
        defer(_emulator, project, "down", name, stack)
        _emulator(project, "up", name, stack)
        containers[name] = run(["docker", "ps", "-q", "--filter", "label=tools.atmos.instance=" + stack + "/emulator/" + name]).stdout.strip()
        check(containers[name] and "\n" not in containers[name], "Missing unique emulator container for " + name)
    k3s, gitea, floci = containers["kubernetes"], containers["gitserver"], containers["aws"]
    def host(container, port):
        binding = _port(container, port).splitlines()[0]
        return "127.0.0.1:" + binding.rsplit(":", 1)[1]
    def networks(container):
        return run(["docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", container]).data
    cluster_networks = networks(k3s)
    def ip(container):
        for network, settings in networks(container).items():
            if network in cluster_networks and settings["IPAddress"]:
                return settings["IPAddress"]
        fail("Emulator does not share a network with the K3s node")
    config = run(["docker", "exec", k3s, "cat", "/etc/rancher/k3s/k3s.yaml"]).stdout
    fs.write_file(work + "/kubeconfig", config.replace("127.0.0.1:6443", host(k3s, "6443")))
    os.setenv("KUBECONFIG", work + "/kubeconfig")
    defer(_diagnostics, work)
    kubectl(["wait", "node", "--all", "--for=condition=Ready", "--timeout=2m"])
    floci_ip = ip(floci)
    image = "atmos-operator-e2e:" + stack
    _runner_image(root, work, k3s, image, floci_ip)
    endpoint = "http://" + host(floci, "4566")
    fixture(work, "runner-rbac", fs.read_file(root + "/operator/demo/rbac.yaml"))
    _setup_irsa(root, work, floci_ip, endpoint, image)
    settings = git_users(work, gitea, "http://" + host(gitea, "3000"), ip(gitea), endpoint)
    return settings, image, floci_ip
