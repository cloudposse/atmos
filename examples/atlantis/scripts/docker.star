# Start and inspect the local services using the invoking Atmos executable.

common = module.load("common.star")

services = {"gitea": "emulator", "atlantis-aws": "emulator", "atlantis": "container"}
owner_label = "atlantis.owner"
subnet = "10.243.125.0/28"
emulator_images = [
    "gitea/gitea:28.3",
    "mirror.gcr.io/floci/floci:2.2.0",
]

def check_host():
    # A version override can select a different CLI for child commands.
    for key in ["ATMOS_VERSION_USE", "ATMOS_USE_VERSION", "ATMOS_VERSION"]:
        if os.getenv(key, ""):
            (errors.build("A version override can change which Atmos binary starts the services.")
                .with_hint("Unset `{}` and run the installed Atmos CLI directly.".format(key))
                .fail())

    result = atmos.version(flags = {"format": "json"}, output = "capture", check = False)
    info = json.decode(result.stdout, default = None)
    if result.exit_code or type(info) != "dict":
        (errors.build("Could not read the host Atmos version.")
            .with_hint("Run `atmos version --format json` and check that it returns valid JSON.")
            .fail())

    required = ["container.managed_network", "emulator.private_ports", "http.follow_redirects"]
    available = info.get("capabilities")
    if type(available) != "dict":
        (errors.build("The host Atmos CLI did not report its capabilities.")
            .with_explanation("Atlantis stopped before contacting Docker to keep Floci private.")
            .with_hint("Use a host build that reports capabilities in `atmos version --format json`.")
            .with_hint("To preview projects without Docker, run `atmos atlantis generate repo-config`.")
            .fail())

    missing = [name for name in required if available.get(name) != True]
    if missing:
        (errors.build("The host Atmos CLI lacks required Atlantis features.")
            .with_explanation("Missing or disabled: " + ", ".join(missing))
            .with_hint("Upgrade the host CLI and check `atmos version --format json` before retrying.")
            .fail())

def prepare_directory():
    fs.mkdir(common.root, parents = True)
    common.run(["chmod", "700", common.root])

def setup():
    # An explicit refresh and automatic first startup share the same lock.
    check_host()
    prepare_directory()
    fs.lock(common.root + "lifecycle.lock", _refresh)

def _refresh():
    if common.current(common.root):
        fail("Run `atmos atlantis down` before setup")
    build_atlantis()
    for image in emulator_images:
        docker_step("Pulling `{}`".format(image), ["pull", image])

def build_atlantis():
    # Docker reuses unchanged layers and invalidates stale image or policy inputs.
    atmos.container("build", "atlantis", flags = {"stack": "local"}, output = "viewport")

def network_name(project):
    # Validate the run ID before using it to select a Docker network.
    if len(project) != 21 or not project.startswith("hello") or not project.isalnum():
        fail("Invalid stack owner")
    return "atlantis-" + project

def native(service, verb, args = []):
    # Run native service operations with only the current project's environment.
    project = common.current(common.root)
    invoke = atmos.container if service == "atlantis" else atmos.emulator

    # Show the viewport spinner during startup, even before the service emits output.
    # Keep logs and command results private for the caller to inspect.
    result = invoke(
        verb, service,
        flags = {"stack": "local"},
        args = args,
        output = "viewport" if verb == "up" else "capture",
        env = {
            "ATLANTIS_NETWORK": network_name(project),
            "ATLANTIS_OWNER": owner_label + "=" + project,
        },
    )
    return result.stdout.strip()

def docker_step(title, args):
    # Display a friendly progress label instead of raw Docker arguments.
    return common.run(["docker"] + args, title = title)

def discover(title = "Finding local services", filters = []):
    # Map Atmos service names to full container IDs, including stopped services.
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

def inspect_network(project, title = "Verifying the demo network"):
    # A name can be reused. Always check the captured ID and private run label.
    network = json.decode(docker_step(
        title,
        ["network", "inspect", network_name(project)],
    ))[0]

    if (network["Name"] != network_name(project) or
        network["Labels"].get("tools.atmos.managed-network") != network["Name"] or
        network["Labels"].get("tools.atmos.stack") != "local" or
        network["Driver"] != "bridge" or network["Internal"] or
        network["IPAM"]["Config"][0]["Subnet"] != subnet):
        fail("Unexpected demo network configuration")
    return network

def inspect_stack(project, require_browser = False, require_gitea = False, removing = False):
    # Return the verified network and its services from the same inspection.
    network = inspect_network(project, None) if removing else inspect_network(project)
    found = discover(None) if removing else discover()
    owned = {}

    # Inspect exactly the discovered IDs in one call. Never request the
    # container environment, which can include the webhook secret.
    projection = (
        '{"Id":{{json .Id}},"Labels":{{json .Config.Labels}},' +
        '"Mounts":{{json .Mounts}},"Running":{{json .State.Running}},' +
        '"NetworkSettings":{{json .NetworkSettings}}}'
    )

    if found:
        rows = docker_step(None if removing else "Checking the demo services", [
            "inspect", "--type", "container", "--format", projection,
        ] + found.values())

        for row in rows.splitlines():
            info = json.decode(row)
            service = info["Labels"].get("tools.atmos.instance", "").split("/")[-1]

            if (service not in found or info["Id"] != found[service] or service in owned or
                info["Labels"].get("tools.atmos.instance") !=
                    "local/" + services[service] + "/" + service or
                info["Labels"].get(owner_label) != project):
                fail("Refusing to operate on a different stack")
            if info["Labels"].get("tools.atmos.managed-network") != network["Id"]:
                fail("The service belongs to another bridge")

            verify_service(info, service, network, removing)
            if (
                (require_browser and service in ["gitea", "atlantis"]) or
                (require_gitea and service == "gitea")
            ):
                _check_published_port(service, info)
            owned[service] = info["Id"]

    if require_gitea and "gitea" not in owned:
        fail("Gitea is unavailable")
    if require_browser and len(owned) != len(services):
        fail("Run `atmos atlantis up` to start the local services.")
    if owned != found:
        fail("Incomplete service inspection")

    if any([peer not in owned.values() for peer in network["Containers"]]):
        fail("Unexpected peer on demo network")
    return network, owned

def _check_published_port(service, info):
    # Check Docker's effective mapping, since a requested binding can be missing.
    port, host = ("3000/tcp", "3002") if service == "gitea" else ("4141/tcp", "4141")
    bindings = (info["NetworkSettings"]["Ports"] or {}).get(port)
    if not info["Running"] or bindings != [{"HostIp": "127.0.0.1", "HostPort": host}]:
        fail("Docker did not publish `{}` on `127.0.0.1:{}`.".format(service, host))

def verify_service(info, service, network, removing = False):
    # Reject an unexpected service or an attachment to a second network.
    if any([mount["Type"] == "volume" for mount in info["Mounts"]]):
        fail("The disposable services must not create persistent Docker volumes")

    if info["Running"]:
        networks = info["NetworkSettings"]["Networks"]
        if (
            networks.keys() != [network["Name"]] or
            networks[network["Name"]]["NetworkID"] != network["Id"]
        ):
            fail("Unexpected network attachment")
        if service not in networks[network["Name"]]["Aliases"]:
            fail("Missing private service alias")
        # An old CLI may have published the default Floci port. Keep identity
        # and membership checks, but let down remove this failed startup.
        if removing and service == "atlantis-aws":
            return
        for port, bindings in (info["NetworkSettings"]["Ports"] or {}).items():
            # Only the two browser services publish ports. Floci stays on the bridge.
            if bindings and port != {"gitea": "3000/tcp", "atlantis": "4141/tcp"}.get(service):
                fail("Unexpected published port on `{}`".format(service))
            if bindings and any([b["HostIp"] != "127.0.0.1" for b in bindings]):
                fail("Only loopback ports are allowed")

def check_prerequisites():
    # Never adopt an existing local instance, even if it is stopped.
    existing = discover("Checking for existing local services")
    if existing:
        fail("Local services already exist: " + ", ".join(existing.keys()))

def start_dependencies():
    # The first emulator creates the declared bridge. Both emulators join it.
    project = "hello" + common.run(["openssl", "rand", "-hex", "8"])

    fs.write_file(common.root + "project", project)
    native("gitea", "up")
    native("atlantis-aws", "up")
    inspect_stack(project, require_gitea = True)
    return project

def network_ids(name):
    return docker_step(None, [
        "network", "ls", "--no-trunc", "-q", "--filter", "name=^" + name + "$",
    ]).splitlines()

def _progress(title, action):
    if hasattr(ui, "spin"):
        return ui.spin(title, action)
    return action()

def remove_services(project):
    for service, label in [("atlantis", "Atlantis"), ("atlantis-aws", "Floci"), ("gitea", "Gitea")]:
        removed = _progress("Stopping " + label, lambda: _stop_service(project, service))
        if removed == None:
            break
        if removed:
            ui.success("Stopped " + label)

    _progress("Verifying cleanup", lambda: _verify_removed(project))
    ui.success("Stack removed: 0 containers, 0 networks, 0 volumes")

def _stop_service(project, service):
    # Atmos removes the bridge with its last member. An interrupted run may
    # already have reached that point, but still needs final verification.
    if not network_ids(network_name(project)):
        return None

    # Recheck ownership immediately before each destructive operation.
    if service not in inspect_stack(project, removing = True)[1]:
        return False

    native(service, "down")
    return True

def _verify_removed(project):
    if discover(None) or network_ids(network_name(project)):
        fail("Service cleanup is incomplete")

    for kind in ["container", "network", "volume"]:
        args = [kind, "ls", "-q", "--filter", "label=" + owner_label + "=" + project]
        if docker_step(None, args + (["-a"] if kind == "container" else [])):
            fail("Unexpected remaining " + kind)

def server(args):
    # Inspect the checkout and plan where Atlantis actually ran Terraform.
    return native("atlantis", "exec", ["--"] + args)

def show_status(project):
    inspect_stack(project)
    atmos.emulator("list", flags = {"stack": "local"})
    print(native("atlantis", "ps"))

def log_container(project):
    _, owned = inspect_stack(project)
    if "atlantis" not in owned:
        (errors.build("The local Atlantis container has not been created.")
            .with_hint("Run `atmos atlantis status` to see which services started.")
            .fail())

    return owned["atlantis"]

log_events = ("Handling Gitea", "Updating Gitea check status", "plan success", "apply success")

def show_logs(project):
    log_container(project)
    found = False

    for line in native("atlantis", "logs").splitlines():
        if line.startswith("{"):
            message = json.decode(line, default = {}).get("msg", "")
            if message.startswith(log_events):
                print(message)
                found = True

    if not found:
        ui.info("No Atlantis webhook or project events yet.")

def follow_logs(container_id):
    # Filter both Docker streams before displaying any output. A replacement
    # stack cannot inherit this stream because Docker receives the full ID.
    if not exec.which("jq"):
        (errors.build("Following Atlantis events requires jq.")
            .with_hint("Install jq or use `atmos atlantis logs` for a snapshot.")
            .fail())

    ui.info("Following Atlantis events. Press Ctrl-C to stop.")
    exec.pipeline([
        ["sh", "-c", 'exec docker logs --follow "$1" 2>&1', "logs", container_id],
        [
            "jq", "--unbuffered", "-Rr", "--argjson", "events", json.encode(log_events),
            "fromjson? | .msg? | strings | . as $msg | " +
            "select(any($events[]; . as $prefix | $msg | startswith($prefix)))",
        ],
    ], output = "stream")
