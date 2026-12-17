"""Run a disposable Gitea PR through Atlantis against a private Floci S3 endpoint.

Setup caches the provider and binaries. Up starts the native local stack and
seeds the repository. Validate opens the PR. Only an explicit reviewed SHA can
trigger apply. Down removes the services before releasing their private network.
"""

root = "../../.context/atlantis-local/"
repo = "/repos/author/hello"
seed = root + "seed"
stack = "stacks/deploy/demo.yaml"
services = {"gitea": "emulator", "atlantis-aws": "emulator", "atlantis": "container"}
owner_label = "atlantis.owner"
subnet = "10.243.125.0/28"
images = [
    "gitea/gitea:28.3",
    "mirror.gcr.io/floci/floci:2.2.0",
    "ghcr.io/runatlantis/atlantis:v0.37.1",
]

# Command output and progress

def run(args, data = None, env = {}, directory = ".", title = ""):
    """Give external work a live spinner. Only short local file operations are silent."""
    clean = [
        "env", "-i",
        "PATH=" + os.getenv("PATH"),
        "HOME=" + os.getenv("HOME"),
        "ATMOS_CHECK_FOR_UPDATES=false",
        "ATMOS_TELEMETRY_ENABLED=false",
        "AWS_EC2_METADATA_DISABLED=true",
        "GIT_CONFIG_GLOBAL=/dev/null",
        "GIT_CONFIG_NOSYSTEM=1",
    ]
    command = clean + [key + "=" + value for key, value in env.items()] + args
    if not title and args[0] not in ["base64", "chmod", "cp", "git", "mv", "openssl"]:
        title = "Running `{}`".format(args[0].split("/")[-1])
    if title:
        return spin(title, command, data, directory)
    result = exec.run(command, stdin = data, working_directory = directory, output = "capture", check = False)
    if result.exit_code:
        fail("{} failed (exit {})".format(args[0], result.exit_code))
    return result.stdout.strip()

def spin(title, command, data, directory):
    """Use the Atmos spinner without streaming credentials, state or API bodies."""
    # steps.spin runs a command string. Pass each argument separately, never
    # interpolate values into shell code. Keep stdin and stdout in a private
    # directory and remove them even when a command fails or is interrupted.
    scratch = fs.mkdtemp(prefix = "atlantis-step-")
    defer(fs.remove, scratch, recursive = True)
    output = scratch + "/output"
    env = {"STEP_OUTPUT": output, "STEP_INPUT": "/dev/null"}
    if data != None:
        env["STEP_INPUT"] = scratch + "/input"
        fs.write_file(env["STEP_INPUT"], data, mode = 0o600)
    words = []
    for i, arg in enumerate(command):
        # Docker templates must bypass Atmos template expansion.
        if i and command[i - 1] == "--format":
            os.setenv("ATLANTIS_DOCKER_FORMAT", arg)
            words.append('"$ATLANTIS_DOCKER_FORMAT"')
            continue
        key = "STEP_ARG_" + str(i)
        env[key] = arg
        words.append('"$' + key + '"')
    steps.spin(
        title = title,
        command = 'exec ' + " ".join(words) + ' <"$STEP_INPUT" >"$STEP_OUTPUT" 2>/dev/null',
        working_directory = fs.resolve(directory),
        env = env,
    )
    if data != None:
        fs.remove(env["STEP_INPUT"])
    result = fs.read_file(output).strip()
    fs.remove(output)
    return result

# Native service discovery and ownership
# Names survive a restart. Full IDs distinguish this run from a replacement.

def network_name(project):
    """Validate the run ID before using it to select a Docker network."""
    if len(project) != 21 or not project.startswith("hello") or not project.isalnum():
        fail("Invalid stack owner")
    return "atlantis-" + project

def native(service, verb, args = []):
    """Run native service operations with only the current project's environment."""
    project = current(root)
    return run(
        [root + "native/atmos", services[service], verb, service, "-s", "local"] + args,
        title = "`atmos {} {} {} -s local`".format(services[service], verb, service),
        env = {
            "ATLANTIS_NETWORK": network_name(project),
            "ATLANTIS_OWNER": owner_label + "=" + project,
        },
    )

def docker_step(title, args):
    """Display a friendly progress label instead of raw Docker arguments."""
    return run(["docker"] + args, title = title)

def discover(title = "Finding local services", filters = []):
    """Map Atmos service names to full container IDs, including stopped services."""
    # Teardown needs stopped containers too. Only the running-status check filters them out.
    names = {"local/" + kind + "/" + name: name for name, kind in services.items()}
    rows = docker_step(title, [
        "container", "ls", "-a", "--no-trunc", "--filter", "label=tools.atmos.instance",
    ] + filters + [
        "--format", '{{.ID}} {{.Label "tools.atmos.instance"}}',
    ])
    found = {}
    for row in rows.splitlines():
        fields = row.split(" ", 1)
        if len(fields) != 2 or not regex.search("^[0-9a-f]{64}$", fields[0]):
            fail("Incomplete Docker service listing")
        if fields[1] not in names:
            continue
        service = names[fields[1]]
        if service in found:
            fail("Ambiguous service identity: `{}`".format(service))
        found[service] = fields[0]
    return found

def inspect_network(project):
    # A name can be reused. Always check the captured ID and private run label.
    network = json.decode(docker_step("Verifying the private network", ["network", "inspect", network_name(project)]))[0]
    if (network["Name"] != network_name(project) or network["Id"] != fs.read_file(root + "network") or
        network["Labels"].get(owner_label) != project or
        network["Driver"] != "bridge" or not network["Internal"] or
        network["IPAM"]["Config"][0]["Subnet"] != subnet):
        fail("Unexpected network identity or isolation")
    return network

def inventory(project):
    """Return service IDs only after checking the bridge and its members."""
    return inspect_stack(project)[1]

def inspect_stack(project, require_browser = False):
    """Return the verified network and its services from the same inspection."""
    network = inspect_network(project)
    found = discover()
    owned = {}
    # Inspect exactly the discovered IDs in one call. Never request the
    # container environment, which can include the webhook secret.
    projection = (
        '{"Id":{{json .Id}},"Labels":{{json .Config.Labels}},' +
        '"Mounts":{{json .Mounts}},"Running":{{json .State.Running}},' +
        '"NetworkSettings":{{json .NetworkSettings}}}'
    )
    if found:
        rows = docker_step("Checking service ownership and isolation", [
            "inspect", "--type", "container", "--format", projection,
        ] + found.values())
        for row in rows.splitlines():
            info = json.decode(row)
            service = info["Labels"].get("tools.atmos.instance", "").split("/")[-1]
            if (service not in found or info["Id"] != found[service] or service in owned or
                info["Labels"].get("tools.atmos.instance") != "local/" + services[service] + "/" + service or
                info["Labels"].get(owner_label) != project):
                fail("Refusing to operate on a different stack")
            verify_service(info, service, network)
            if require_browser and service in ["gitea", "atlantis"]:
                _check_published_port(service, info)
            owned[service] = info["Id"]
    if require_browser and len(owned) != len(services):
        fail("Run `atmos atlantis up` to start the local services.")
    if owned != found:
        fail("Incomplete service inspection")
    if any([peer not in owned.values() for peer in network["Containers"]]):
        fail("Unexpected peer on private network")
    return network, owned

def _check_published_port(service, info):
    """Check Docker's effective mapping, since a requested binding can be missing."""
    port, host = ("3000/tcp", "3002") if service == "gitea" else ("4141/tcp", "4141")
    bindings = (info["NetworkSettings"]["Ports"] or {}).get(port)
    if not info["Running"] or bindings != [{"HostIp": "127.0.0.1", "HostPort": host}]:
        fail("Docker did not publish `{}` on `127.0.0.1:{}`.".format(service, host))

def verify_service(info, service, network):
    """Reject an unexpected service or an attachment to a second network."""
    if any([mount["Type"] == "volume" for mount in info["Mounts"]]):
        fail("The disposable services must not create persistent Docker volumes")
    if info["Running"]:
        networks = info["NetworkSettings"]["Networks"]
        if networks.keys() != [network["Name"]] or networks[network["Name"]]["NetworkID"] != network["Id"]:
            fail("Unexpected network attachment")
        if service not in networks[network["Name"]]["Aliases"]:
            fail("Missing private service alias")
        for bindings in (info["NetworkSettings"]["Ports"] or {}).values():
            if bindings and any([b["HostIp"] != "127.0.0.1" for b in bindings]):
                fail("Only loopback ports are allowed")

# Gitea API and demo identities
# The author opens the PR, the reviewer approves it and the robot reports results.

def private_curl(options, config, title):
    # Keep API traffic on the stack network. Send credentials over stdin
    # to the verified Gitea container so they never appear in process arguments.
    instance = inventory(current(root))["gitea"]
    return run([
        "docker", "exec", "-i", "--user", "git", instance,
        "curl", "-q", "--fail-early", "--config", "-",
    ] + options, config, title = title)

def private_http(options, url, config, title):
    """Keep local requests off inherited proxies and limit each attempt to ten seconds."""
    return private_curl(["--noproxy", "*", "--max-time", "10"] + options + [url], config, title)

def request(path, user = "", body = None, method = "POST", title = "Contacting Gitea"):
    """Call the Gitea API as a demo user and decode its JSON response."""
    # Pass credentials over stdin and disable proxy/config inheritance.
    config = ""
    if user:
        config = 'header = "Authorization: token ' + fs.read_file(root + user) + '"\n'
    if body != None:
        config += 'request = "' + method + '"\nheader = "Content-Type: application/json"\n'
        # Encode the API body as JSON, then quote it as a single curl config value.
        config += "data = " + json.encode(json.encode(body)) + "\n"
    # Gitea derives clone URLs from Host. Keep webhook payloads on private DNS.
    result = private_http(
        ["-fsS", "--header", "Host: gitea:3000"],
        "http://127.0.0.1:3000/api/v1" + path, config, title,
    )
    return json.decode(result) if result else None

def account_post(path, credentials, body):
    # Each curl --next resets authentication and the per-request safety options.
    return "\n".join([
        "silent",
        "fail",
        'noproxy = "*"',
        "max-time = 10",
        'url = "http://127.0.0.1:3000/api/v1' + path + '"',
        "user = " + json.encode(credentials),
        'header = "Content-Type: application/json"',
        "data = " + json.encode(json.encode(body)),
        'write-out = "\\nstatus:%{http_code}\\n"',
    ])

def create_accounts():
    """Create the three accounts and issue their tokens in one verified Gitea exec."""
    names = ["author", "reviewer", "robot"]
    requests = []
    for name in names:
        password = run(["openssl", "rand", "-hex", "24"])
        create = account_post("/admin/users", "atmos:atmos", {
            "username": name,
            "email": name + "@example.org",
            "password": password,
            "must_change_password": False,
        })
        # Discard the user profile. Only token responses need to be read.
        requests.append(create + '\noutput = "/dev/null"')
        requests.append(account_post("/users/" + name + "/tokens", name + ":" + password, {
            "name": "atlantis",
            "scopes": ["all"],
        }))

    # Keep each create before its token request. One curl process reuses the
    # loopback connection and --fail-early stops the batch on an HTTP error.
    response = private_curl([], "\nnext\n".join(requests) + "\n", "Creating Gitea accounts and tokens")
    parts = (response + "\n").split("status:201\n")
    if len(parts) != len(requests) + 1 or parts[-1]:
        fail("Gitea did not confirm all account and token requests")
    tokens = {}
    for i, name in enumerate(names):
        token = json.decode(parts[2 * i + 1], None)
        if type(token) != "dict" or not token.get("sha1"):
            fail("Missing Gitea token for `{}`".format(name))
        tokens[name] = token["sha1"]
    for name in names:
        fs.write_file(root + name, tokens[name])
        ui.success("Gitea account ready: `{}`".format(name))

# Keep the lock outside the files removed by teardown. Snapshot the project
# before waiting so an old down cannot follow a new up into the next run.
def current(directory):
    """Read the run identifier that ties local files to the running services."""
    marker = directory + "project"
    return fs.read_file(marker) if fs.exists(directory) and fs.exists(marker) else None

def start(directory, create):
    """Serialize startup so two terminals cannot seed the same stack."""
    fs.lock(directory + "lifecycle.lock", _start, args = [directory, create])

def _start(directory, create):
    """Distinguish a running stack from an incomplete startup before creating anything."""
    project = current(directory)
    if project == None:
        create()
        return

    # A marker survives interrupted startup. Only report a running stack when
    # all three native instances belong to this generation and its network.
    marker = directory + "network"
    network_id = fs.read_file(marker) if fs.exists(marker) else ""
    if regex.search("^[0-9a-f]{64}$", network_id):
        network_name(project)  # Validate the saved owner before filtering by it.
        running = discover("Checking the local Atlantis stack", [
            "--filter", "label=" + owner_label + "=" + project,
            "--filter", "network=" + network_id,
            "--filter", "status=running",
        ])
        if len(running) == len(services):
            inspect_stack(project, require_browser = True)
            ready(already_running = True)
            return
    fail("The local Atlantis stack is incomplete. Run `atmos atlantis down`, then `atmos atlantis up`.")

# Keep validation and approval on one generation, including the wait for
# feedback. A second approval must not queue behind an in-flight apply.
def in_project(directory, action, args = []):
    """Keep the operation on the run selected before waiting for the lock."""
    project = current(directory)
    if not project:
        fail("Run `atmos atlantis up` first")
    fs.lock(directory + "lifecycle.lock", _run, args = [directory, project, action, args])

def _run(directory, project, action, args):
    """Reject a command if another terminal replaced the stack while it waited."""
    if not project or current(directory) != project:
        fail("Stack changed or stopped. Start over.")
    action(project, *args)

def review_once(directory, project, review, apply):
    # Reserve before the first remote write. If the response is lost, never
    # retry an ambiguous apply against the same disposable PR.
    if current(directory) != project or fs.exists(directory + "approval"):
        return None
    fs.write_file(directory + "approval", project)
    result = review()
    if current(directory) != project:
        return None
    return (result, apply())

def stop(directory, expected, destroy):
    """Wait for active work, then remove only the run the caller observed."""
    if expected != None:
        fs.lock(
            directory + "lifecycle.lock", _stop,
            args = [directory, expected, destroy],
            wait = True, timeout = "2m",
        )

def _stop(directory, expected, destroy):
    """Leave a newer run intact if cleanup waited behind a restart."""
    if current(directory) != expected:
        return
    destroy(expected)
    for path in [
        "seed", "server.env", "network", "author", "reviewer", "robot",
        "revision", "digest", "approval", "project",
    ]:
        if fs.exists(directory + path):
            fs.remove(directory + path, recursive = True)


recording = "../../.context/atlantis-native-recording/"

def report(action, lines):
    """Show the result and optionally save the same lines for the walkthrough."""
    # Keep only the same safe summary printed to the reader. Never capture raw API responses.
    text = "\n".join(lines)
    print(text)
    if os.getenv("ATLANTIS_RECORD", "") == "true":
        fs.mkdir(recording, parents = True)
        if action == "up":
            for old in ["up", "validate", "approve", "down"]:
                if fs.exists(recording + old):
                    fs.remove(recording + old)
        fs.write_file(recording + action, text + "\n")

# Prepare dependencies and seed the repository

def setup():
    """Fetch dependencies before the isolated workflow. Never pull on startup."""
    if fs.exists(root) and current(root):
        fail("Run `atmos atlantis down` before setup")
    if not fs.exists(root):
        fs.mkdir(root, parents = True)
    run(["chmod", "700", root])
    # Use this checkout's network-aware CLI even if PATH contains an older release.
    fs.mkdir(root + "native", parents = True)
    run(
        ["go", "build", "-p", "2", "-o", fs.resolve(root + "native/atmos"), "."],
        directory = "../..",
        title = "Building Atmos for this machine",
    )
    for image in images:
        run(["docker", "pull", image], title = "Pulling `{}`".format(image))
    arch = docker_step("Checking Docker architecture", ["version", "--format", "{{.Server.Arch}}"])
    if arch not in ["amd64", "arm64"]:
        fail("Expected a Linux amd64 or arm64 Docker server")
    run(
        ["go", "build", "-p", "2", "-o", fs.resolve(root + "atmos"), "."],
        env = {"GOOS": "linux", "GOARCH": arch, "CGO_ENABLED": "0"},
        directory = "../..",
        title = "Building Atmos for the Atlantis container",
    )
    mirror = root + "mirror/registry.terraform.io/hashicorp/aws/"
    fs.mkdir(mirror, parents = True)
    archive = "terraform-provider-aws_6.52.0_linux_" + arch + ".zip"
    path = mirror + archive
    if not fs.exists(path):
        run([
            "curl", "-q", "-fsS", "--max-time", "180", "--max-filesize", "314572800",
            "-o", path + ".part",
            "https://releases.hashicorp.com/terraform-provider-aws/6.52.0/" + archive,
        ], title = "Downloading the offline AWS provider")
        verify_provider(path + ".part")
        run(["mv", path + ".part", path])
    verify_provider(path)

def verify_provider(path):
    """Check the archive against the pinned checksum before Terraform loads it."""
    digest = run(["shasum", "-a", "256", path], title = "Verifying the AWS provider checksum").split()[0]
    if '"zh:' + digest + '"' not in fs.read_file("seed/.terraform.lock.hcl"):
        fail("Unexpected provider checksum")

def generate(directory):
    """Require both deployments in the real generated repository configuration."""
    run(["atmos", "atlantis", "generate", "repo-config"], directory = directory, title = "Generating Atlantis projects")
    config = yaml.decode(fs.read_file(directory + "/atlantis.yaml"))
    if sorted([p["name"] for p in config["projects"]]) != ["demo-hello", "qa-hello"]:
        fail("Expected both projects")

def encode(value):
    """Keep file contents on one line for the Gitea contents API."""
    return run(["base64"], value).replace("\n", "")

def up():
    """Start three native services on a fresh internal network and register the webhook."""
    if not fs.exists(root) or not all([fs.exists(root + path) for path in ["atmos", "native/atmos"]]):
        fail("Run `atmos atlantis setup`")
    start(root, _up)

def _up():
    """Run startup under the lifecycle lock, in the order the services need each other."""
    _check_prerequisites()
    project = _create_network()
    _start_dependencies(project)
    create_accounts()
    _create_repository()
    prepare_repository(seed)
    _push_stacks()
    _connect_atlantis(project)
    _verify_initial_state()
    ready()

def _check_prerequisites():
    """Fail before creating resources if setup is incomplete or service names are taken."""
    arch = docker_step("Checking Docker architecture", ["version", "--format", "{{.Server.Arch}}"])
    archive = "terraform-provider-aws_6.52.0_linux_" + arch + ".zip"
    verify_provider(root + "mirror/registry.terraform.io/hashicorp/aws/" + archive)
    # Never adopt an existing local instance, even if it is stopped.
    existing = discover("Checking for existing local services")
    if existing:
        fail("Local services already exist: " + ", ".join(existing.keys()))
    for image in images:
        docker_step("Checking `{}`".format(image), ["image", "inspect", "--format", "{{.Id}}", image])

def _create_network():
    """Record the run before Docker creates anything so interrupted startup is recoverable."""
    project = "hello" + run(["openssl", "rand", "-hex", "8"])
    name = network_name(project)
    if network_ids(name):
        fail("Refusing to adopt an existing network")
    fs.write_file(root + "project", project)
    network_id = docker_step("Creating the private network", [
        "network", "create", "--internal", "--driver", "bridge",
        "--subnet", subnet, "--label", owner_label + "=" + project, name,
    ])
    fs.write_file(root + "network", network_id)
    inspect_network(project)
    return project

def _start_dependencies(project):
    """Start Gitea and Floci before Atlantis needs the repository and S3 endpoint."""
    for service in ["gitea", "atlantis-aws"]:
        native(service, "up")
        if service not in inventory(project):
            fail("Missing service: `{}`".format(service))

def _create_repository():
    """Let the reviewer approve PRs and the bot post results in the author's repository."""
    request("/user/repos", "author", {
        "name": "hello",
        "auto_init": True,
        "private": False,
        "default_branch": "main",
    }, title = "Creating the Gitea repository")
    for user in ["reviewer", "robot"]:
        request(
            repo + "/collaborators/" + user, "author", {"permission": "write"}, "PUT",
            title = "Granting repository access to `{}`".format(user),
        )

def prepare_repository(directory):
    """Generate both workflows in an isolated repository without running Terraform."""
    # The quick example stays provider-free. Only this isolated checkout uses S3.
    fs.mkdir(directory)
    run(["git", "init", "-q"], directory = directory)
    run(["cp", "-R", "components", "stacks", "atmos.yaml", directory])
    fs.remove(directory + "/stacks/deploy/local.yaml")
    for stage in ["demo", "qa"]:
        path = directory + "/stacks/deploy/" + stage + ".yaml"
        deployment = yaml.decode(fs.read_file(path))
        backend = yaml.decode(fs.read_file("seed/backend.yaml").replace("STAGE", stage))
        deployment["components"]["terraform"]["hello"].update(backend)
        fs.write_file(path, json.indent(json.encode(deployment)), overwrite = True)
    run(["cp", "seed/bucket.tf", "seed/.terraform.lock.hcl", directory + "/components/terraform/hello/"])
    generate(directory)

def _push_stacks():
    """Send only the demo files, keeping local credentials out of the initial commit."""
    paths = [
        "atmos.yaml",
        "atlantis.yaml",
        stack,
        "stacks/deploy/qa.yaml",
        "components/terraform/hello/main.tf",
        "components/terraform/hello/bucket.tf",
        "components/terraform/hello/.terraform.lock.hcl",
    ]
    files = [
        {"operation": "create", "path": path, "content": encode(fs.read_file(seed + "/" + path))}
        for path in paths
    ]
    request(repo + "/contents", "author", {
        "files": files,
        "message": "Seed both stacks",
    }, title = "Pushing the demo and QA stacks")

def _connect_atlantis(project):
    """Start the server and register its webhook with the same webhook secret."""
    secret = run(["openssl", "rand", "-hex", "32"])
    fs.write_file(root + "server.env", "\n".join([
        "ATLANTIS_GITEA_WEBHOOK_SECRET=" + secret,
        "ATLANTIS_GITEA_TOKEN=" + fs.read_file(root + "robot"),
        "",
    ]))
    native("atlantis", "up")
    wait_for_atlantis(project)
    # Register only after readiness so Gitea's first delivery reaches the server.
    request(repo + "/hooks", "author", {
        "type": "gitea",
        "active": True,
        "events": ["pull_request", "issue_comment"],
        "config": {
            "url": "http://atlantis:4141/events",
            "content_type": "json",
            "secret": secret,
        },
    }, title = "Registering the Gitea webhook")

def _verify_initial_state():
    """Confirm both buckets are absent so later steps can show when each appears."""
    check_buckets(False, False)
    report("up", [
        "Stack local: emulator.gitea, emulator.atlantis-aws (Floci), container.atlantis",
        "Floci: no state or resource buckets before plan",
    ])

# Browser URLs use host loopback. Webhooks and Git traffic use service DNS.
gitea_url = "http://127.0.0.1:3002/author/hello"
atlantis_url = "http://127.0.0.1:4141"

def _browser_links():
    """Keep both URLs visible in terminals without clickable links."""
    return "- **Gitea repository** " + gitea_url + "\n- **Atlantis dashboard** " + atlantis_url

def ready(already_running = False):
    """Show the next steps once the local stack is ready."""
    title = "Local Atlantis is already running" if already_running else "Local Atlantis is ready"
    steps.style(markdown = True, content = """## {}

{}

### Try it

1. Run `atmos atlantis open` to visit both services in your browser.
2. Run `atmos atlantis validate` to open a pull request for `demo-hello`.
3. Review the plan in Gitea. QA should have no changes.

Run `atmos atlantis down` to remove the stack when finished.
""".format(title, _browser_links()))

def open_browser(headless = False):
    """Open both published services through Atmos or print their URLs for headless use."""
    in_project(root, _open_browser, [headless])

def _open_browser(project, headless):
    # Verify the published ports belong to this run before contacting localhost.
    inspect_stack(project, require_browser = True)
    for url in [gitea_url, atlantis_url]:
        code = run([
            "curl", "-q", "--noproxy", "*", "--max-time", "8", "-sS",
            "-o", "/dev/null", "-w", "%{http_code}", url,
        ], title = "Checking `{}`".format(url))
        if code != "200":
            fail("`{}` returned HTTP {}".format(url, code))
    steps.style(markdown = True, content = _browser_links())
    if not headless:
        browser.open(gitea_url)
        browser.open(atlantis_url)

def wait_for_atlantis(project):
    """Keep the spinner active through every readiness retry on the private network."""
    _, owned = inspect_stack(project, require_browser = True)
    # Probe from the verified webhook sender. Keep the whole retry loop inside
    # the spinner and discard the response body, even on a failed attempt.
    docker_step("Waiting for Atlantis to accept webhook requests", [
        "exec", "--user", "git", owned["gitea"],
        "curl", "-q", "--noproxy", "*", "--max-time", "10",
        "--retry", "15", "--retry-connrefused", "--retry-delay", "1",
        "-fsS", "--output", "/dev/null", "http://atlantis:4141/healthz",
    ])

def status():
    """Show the live services discovered by Atmos."""
    print(run([root + "native/atmos", "emulator", "list", "-s", "local"]))
    print(native("atlantis", "ps"))

def logs():
    """Show only safe Atlantis event summaries."""
    events = ("Handling Gitea", "Updating Gitea check status", "plan success", "apply success")
    for line in native("atlantis", "logs").splitlines():
        if line.startswith("{"):
            message = json.decode(line).get("msg", "")
            if message.startswith(events):
                print(message)

def down():
    """Remove only the generation observed before waiting for the lock."""
    project = current(root)
    if not project:
        ui.info("No local Atlantis stack to remove")
        return
    if os.getenv("ATLANTIS_PROJECT", project) != project:
        fail("The local stack changed. Refusing to stop a different run.")
    stop(root, project, _remove_services)

def network_ids(name):
    """Find exact name matches so startup cannot adopt an existing bridge."""
    return docker_step("Checking the network name", [
        "network", "ls", "--no-trunc", "-q", "--filter", "name=^" + name + "$",
    ]).splitlines()

def _remove_services(project):
    """Handle partial startup and remove the bridge only after its services are gone."""
    if not fs.exists(root + "network"):
        name = network_name(project)
        ids = network_ids(name)
        if not ids:
            if discover("Checking for remaining services"):
                fail("Missing network identity for existing services")
            return
        network = json.decode(run(["docker", "network", "inspect", name]))[0]
        if (ids != [network["Id"]] or network["Name"] != name or
            network["Labels"].get(owner_label) != project or network["Containers"]):
            fail("Cannot verify interrupted network creation")
        fs.write_file(root + "network", network["Id"])
    for service in ["atlantis", "atlantis-aws", "gitea"]:
        if service in inventory(project):
            native(service, "down")
    network, remaining = inspect_stack(project)
    if remaining or network["Containers"]:
        fail("Other services are still attached")
    docker_step("Removing the private network", ["network", "rm", network["Id"]])
    for kind in ["container", "network", "volume"]:
        args = [kind, "ls", "-q", "--filter", "label=" + owner_label + "=" + project]
        if docker_step("Checking for leftover " + kind + "s", args + (["-a"] if kind == "container" else [])):
            fail("Unexpected remaining " + kind)
    report("down", ["Stack removed: 0 containers, 0 networks, 0 volumes"])

# Read S3 independently of Terraform, using Floci's private DNS name and dummy credentials.
def check_buckets(backend, resource):
    # Check all four statuses over one connection from a freshly verified
    # Gitea instance. A missing bucket is expected, so inspect 404 explicitly.
    expected = {
        "atlantis-demo-state": backend,
        "atlantis-demo-hello": resource,
        "atlantis-qa-state": False,
        "atlantis-qa-hello": False,
    }
    title = "Checking demo and QA buckets in Floci" if backend else "Checking that Floci starts empty"
    options = [
        "--noproxy", "*", "--max-time", "10", "--silent",
        "--aws-sigv4", "aws:amz:us-east-1:s3", "--write-out", "%{http_code}\\n",
    ]
    for bucket in expected:
        options.extend(["--output", "/dev/null", "http://aws:4566/" + bucket + "/"])
    codes = private_curl(options, 'user = "test:test"\n', title).splitlines()
    if len(codes) != len(expected):
        fail("Incomplete Floci bucket check")
    for i, bucket in enumerate(expected):
        if codes[i] != ("200" if expected[bucket] else "404"):
            fail("Unexpected Floci response for `{}`: {}".format(bucket, codes[i]))

def remote_state():
    # Never print the state. Verify the managed object, not just an output string.
    state = json.decode(private_http(
        ["-fsS", "--aws-sigv4", "aws:amz:us-east-1:s3"],
        "http://aws:4566/atlantis-demo-state/demo/hello.tfstate",
        'user = "test:test"\n',
        "Verifying the Terraform state in Floci",
    ))
    resources = state["resources"]
    if len(resources) != 1:
        fail("Expected exactly one managed bucket")
    bucket = resources[0]
    if (bucket["mode"] != "managed" or bucket["type"] != "aws_s3_bucket" or
        bucket["instances"][0]["attributes"]["id"] != "atlantis-demo-hello"):
        fail("Remote state does not match the reviewed bucket")
    if state["outputs"]["message"]["value"] != "Reviewed locally (demo)":
        fail("Unexpected demo output")
    return state

def verify_reuse(after):
    # Another PR command must plan against the existing object, without applying again.
    request_id = request(
        repo + "/issues/1/comments", "reviewer", {"body": "atlantis plan -p demo-hello"},
        title = "Requesting a second plan against the saved state",
    )["id"]
    body = feedback("Ran Plan", after = request_id)
    if "No changes" not in body and "no changes" not in body:
        fail("The second plan did not reuse the reviewed state")
    check_buckets(True, True)
    if remote_state()["lineage"] != after["lineage"]:
        fail("The second plan replaced the state")

def validate():
    """Open one demo-only PR and verify its automatically provisioned backend."""
    in_project(root, _validate)

def _validate(project):
    """Change only demo so QA provides a control for project selection."""
    check_buckets(False, False)
    source = request(repo + "/contents/" + stack, "author")
    changed = fs.read_file(seed + "/" + stack).replace("Hello from Atlantis", "Reviewed locally")
    commit = request(repo + "/contents/" + stack, "author", {
        "new_branch": "change",
        "sha": source["sha"],
        "content": encode(changed),
        "message": "Change demo greeting",
    }, "PUT")
    pr = request(repo + "/pulls", "author", {
        "title": "Change demo greeting",
        "head": "change",
        "base": "main",
    }, title = "Opening the demo pull request in Gitea")
    if pr["number"] != 1 or pr["head"]["sha"] != commit["commit"]["sha"]:
        fail("Unexpected PR head")
    review_plan(pr)

def robot_feedback(comments, after):
    """Ignore user comments and bot replies from earlier commands."""
    return [c["body"] for c in comments if c["id"] > after and c["user"]["login"] == "robot"]

def feedback(needle, after = 0):
    """Wait for a new bot reply about demo and reject any unexpected QA work."""
    title = "Waiting for Atlantis to " + ("apply the reviewed plan" if needle == "Ran Apply" else "plan `demo-hello`")
    for i in range(30):
        comments = request(repo + "/issues/1/comments", "reviewer", title = title)
        for body in robot_feedback(comments, after):
            if "qa-hello" in body or "Error" in body or "Failed" in body:
                fail("Unexpected PR feedback. Check `atmos atlantis logs`")
            if needle in body and "demo-hello" in body:
                return body
        if i < 29:
            steps.spin(title = title, command = "sleep 1")
    fail("Timed out awaiting Atlantis " + needle)

def server(args):
    """Inspect the checkout and plan where Atlantis actually ran Terraform."""
    return native("atlantis", "exec", ["--"] + args)

# Review and apply
# The commit identifies the source. The digest identifies the plan produced from it.

def verify_revision(revision):
    """Compare the PR and Atlantis checkout with the one expected demo edit."""
    head = request(repo + "/pulls/1", "reviewer")["head"]["sha"]
    if head != revision or server(["git", "-C", checkout, "rev-parse", "HEAD"]) != revision:
        fail("The checkout or PR changed. Start over.")
    files = request(repo + "/pulls/1/files", "reviewer")
    if [f["filename"] for f in files] != [stack]:
        fail("Only the demo stack may change")
    expected = fs.read_file(seed + "/" + stack).replace("Hello from Atlantis", "Reviewed locally")
    if server(["cat", checkout + "/" + stack]) != expected.strip():
        fail("Unexpected demo change")

def approve(revision):
    """Review only the exact PR head and saved plan inspected during validation."""
    in_project(root, _approve, [revision])

def _review(revision):
    """Attach the review to the exact commit the user inspected."""
    review = request(repo + "/pulls/1/reviews", "reviewer", {
        "event": "APPROVED",
        "commit_id": revision,
        "body": "Reviewed demo greeting and saved plan for " + revision,
    }, title = "Recording the review in Gitea")
    if review["state"] != "APPROVED" or review["commit_id"] != revision:
        fail("Review does not match PR head")
    return review

def _apply():
    """Ask Atlantis to apply only the saved demo plan through a PR comment."""
    return request(
        repo + "/issues/1/comments", "reviewer", {"body": "atlantis apply -p demo-hello"},
        title = "Requesting the reviewed apply",
    )

def _approve(project, revision):
    """Recheck the reviewed inputs before posting the apply command."""
    ui.info("Checking the reviewed revision and saved plan")
    inventory(project)
    if os.getenv("ATLANTIS_PROJECT", project) != project:
        fail("Stack changed during the approval test")
    if not revision or revision != fs.read_file(root + "revision"):
        fail("Supply the full reviewed SHA from `atmos atlantis validate`")
    if fs.exists(root + "approval"):
        fail("Approval already attempted. Start over.")
    check_buckets(True, False)
    verify_revision(revision)
    # Re-planning can replace a plan even if the PR revision is unchanged.
    if plan_digest() != fs.read_file(root + "digest"):
        fail("The saved plan changed")
    result = review_once(root, project, lambda: _review(revision), _apply)
    if not result:
        fail("Stack changed or approval already attempted. Start over.")
    review, comment = result
    applied = feedback("Ran Apply", after = comment["id"])
    check_buckets(True, True)
    state = remote_state()
    if plan_digest() != fs.read_file(root + "digest"):
        fail("Plan changed during apply")
    verify_reuse(state)
    evidence = native("atlantis", "logs")
    if "qa-hello" in evidence or "Handling Gitea Pull Request" not in evidence:
        fail("Unexpected webhook or project activity")
    for action in ["plan", "apply"]:
        if "atlantis/" + action + ": demo-hello' to 'success'" not in evidence:
            fail("Missing successful project check for " + action)
    report("approve", [
        "Review #{} by {}: {} {}".format(
            review["id"], review["user"]["login"], review["state"], review["commit_id"],
        ),
        "PR comment: " + comment["body"],
        applied.splitlines()[0],
        "Applied plan SHA256: " + fs.read_file(root + "digest"),
        "Floci: atlantis-demo-hello in remote state",
        "Second plan: no changes",
        "demo/hello.tfstate: " + state["outputs"]["message"]["value"],
        "qa-hello: no plan, no apply, no state",
    ])
    steps.style(markdown = True, content = """## Demo applied

The second plan found no changes. QA is unchanged.

Run `atmos atlantis down` to remove the local stack.
""")

checkout = "/home/atlantis/.atlantis/repos/author/hello/1/default"

def plan_digest():
    """Fingerprint the one saved demo plan so approval can detect a replacement."""
    plan = server(["find", checkout, "-name", "*.tfplan"])
    if not plan or "\n" in plan or "demo-hello" not in plan:
        fail("Expected exactly one saved demo plan")
    return server(["sha256sum", plan]).split()[0]

def review_plan(pr):
    """Save the revision and plan digest together only after verifying the demo change."""
    revision = pr["head"]["sha"]
    body = feedback("Ran Plan")
    if "Reviewed locally (demo)" not in body:
        fail("Unexpected planned output")
    verify_revision(revision)
    if "aws_s3_bucket.hello" not in body:
        fail("Expected the demo bucket in the plan")
    check_buckets(True, False)
    digest = plan_digest()
    fs.write_file(root + "digest", digest)
    fs.write_file(root + "revision", revision)
    report("validate", [
        "Gitea PR #{}: {} @ {}".format(pr["number"], pr["title"], revision),
        stack + ": Hello from Atlantis -> Reviewed locally",
        body.splitlines()[0],
        next_line(body, "message ="),
        "Atmos provisioned atlantis-demo-state. Resource bucket absent.",
        "Saved plan SHA256: " + digest,
    ])
    steps.style(markdown = True, content = """## Review the saved plan

Review the change and plan in Gitea.

{}/pulls/{}

**Only after review**, apply this exact revision.

```shell
atmos atlantis approve --revision={}
```
""".format(gitea_url, pr["number"], revision))

def next_line(body, needle):
    """Extract one expected plan line without printing the entire Terraform response."""
    for line in body.splitlines():
        if needle in line:
            return line.strip()
    fail("Missing planned output")
