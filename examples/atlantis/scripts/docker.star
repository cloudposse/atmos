# Start and inspect the local services using the invoking Atmos executable.

common = module.load("common.star")

services = {"gitea": "emulator", "atlantis-aws": "emulator", "atlantis": "container"}
owner_label = "atlantis.owner"
subnet = "10.243.125.0/28"
emulator_images = [
    "gitea/gitea:28.3",
    "mirror.gcr.io/floci/floci:2.2.0",
]

def check_host(dev = False):
    if dev:
        check_checkout()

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

    required = ["container.managed_network", "emulator.private_ports", "http.follow_redirects", "ci.atlantis"]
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
        fail("Run `atmos atlantis reset` to discard the current demo before setup")
    build_atlantis()
    for image in emulator_images:
        docker_step("Pulling `{}`".format(image), ["pull", image])

def build_atlantis():
    # Docker reuses unchanged layers and invalidates stale image or policy inputs.
    result = atmos.container(
        "build", "atlantis",
        flags = {"stack": "local"},
        output = "viewport",
        check = False,
    )
    check_release_build(result.exit_code)

def check_release_build(exit_code):
    if exit_code:
        (errors.build("Could not build the Atlantis runner with Atmos 1.236.0.")
            .with_explanation("The image build requires the published Linux image and native Atlantis CI support.")
            .with_hint("Check the build output for image availability or compatibility errors.")
            .with_hint("From examples/atlantis in the Atmos checkout, run `atmos atlantis up --dev`.")
            .fail())

def prepare_runner(dev):
    if dev:
        build_dev()
    else:
        build_atlantis()

def check_checkout():
    root = fs.resolve("../..")
    if (
        not fs.exists(root + "/.atmos.d/build.yaml") or
        not fs.exists(root + "/go.mod") or
        not fs.read_file(root + "/go.mod").startswith("module github.com/cloudposse/atmos\n") or
        fs.resolve(".") != root + "/examples/atlantis"
    ):
        (errors.build("Development mode requires the Atmos source checkout.")
            .with_hint("Run `atmos atlantis up --dev` from examples/atlantis in the Atmos repository.")
            .fail())

def runner_image(directory, project):
    marker = directory + "dev"
    if not fs.exists(marker):
        return "atmos-atlantis:local"
    if fs.read_file(marker) != project:
        fail("Development image marker belongs to another demo")
    return "atmos-atlantis:dev"

def check_mode(directory, project, dev):
    saved_dev = runner_image(directory, project) == "atmos-atlantis:dev"
    if saved_dev != dev:
        resume = "atmos atlantis up" + (" --dev" if saved_dev else "")
        (errors.build("The saved demo uses a different runner image.")
            .with_hint("Resume it with `" + resume + "`.")
            .with_hint("Add `--reset` to discard its data and switch runners.")
            .fail())

def linux_arch(platform):
    return {
        "linux/amd64": "amd64",
        "linux/x86_64": "amd64",
        "linux/arm64": "arm64",
        "linux/aarch64": "arm64",
    }.get(platform)

def build_dev():
    platform = docker_step("Checking the Docker server architecture", [
        "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}",
    ])
    arch = linux_arch(platform)
    if not arch:
        fail("Unsupported Docker server platform: " + platform)

    override = os.getenv("DOCKER_DEFAULT_PLATFORM", "")
    if override and linux_arch(override) != arch:
        (errors.build("DOCKER_DEFAULT_PLATFORM conflicts with the Docker server architecture.")
            .with_hint("Unset DOCKER_DEFAULT_PLATFORM before running `atmos atlantis up --dev`.")
            .fail())

    # Keep the host binary, credentials and demo data outside the build context.
    context = fs.mkdtemp(prefix = "atlantis-dev-")
    defer(fs.remove, context, recursive = True)
    common.run(["cp", "image/Dockerfile.dev", context + "/Dockerfile"])
    common.run(["cp", "image/repos.yaml", context + "/repos.yaml"])

    checkout = fs.resolve("../..")
    ui.spin("Building Atmos from this checkout for linux/" + arch, lambda: atmos.run(
        ["build", "binary", "--target=linux", "--output=" + context + "/atmos"],
        working_directory = checkout,
        output = "capture",
        env = {"GOARCH": arch, "ATMOS_CLI_CONFIG_PATH": checkout},
    ))

    atmos.container(
        "build", "atlantis-dev",
        flags = {"stack": "local"},
        env = {"ATLANTIS_DEV_CONTEXT": context},
        output = "viewport",
    )

    actual = docker_step("Verifying the development image", [
        "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", "atmos-atlantis:dev",
    ])
    if actual != "linux/" + arch:
        fail("Development image platform mismatch: " + actual)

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
            "ATLANTIS_RUNNER_IMAGE": runner_image(common.root, project),
            "ATLANTIS_NETWORK": network_name(project),
            "ATLANTIS_GITEA_VOLUME": volume_name(project, "gitea"),
            "ATLANTIS_FLOCI_VOLUME": volume_name(project, "atlantis-aws"),
            "ATLANTIS_OWNER": owner_label + "=" + project,
        },
    )
    return result.stdout.strip()

def docker_step(title, args):
    # Display a friendly progress label instead of raw Docker arguments.
    endpoint = {}
    for key in ["DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_API_VERSION"]:
        value = os.getenv(key, "")
        if value:
            endpoint[key] = value
    return common.run(["docker"] + args, title = title, env = endpoint)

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

def inspect_stack(project, require_browser = False, require_gitea = False, removing = False, persistent = False):
    # Return the verified network and its services from the same inspection.
    network = inspect_network(project, None) if removing else inspect_network(project)
    found = discover(None) if removing else discover()
    owned = {}

    # Inspect exactly the discovered IDs in one call. Never request the
    # container environment, which can include the webhook secret.
    projection = (
        '{"Id":{{json .Id}},"Labels":{{json .Config.Labels}},' +
        '"PublishAll":{{json .HostConfig.PublishAllPorts}},' +
        '"AutoRemove":{{json .HostConfig.AutoRemove}},"Bindings":{{json .HostConfig.PortBindings}},' +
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

            if require_browser and not info["Running"]:
                fail("Service " + service + " is stopped. Resume the demo before continuing.")
            verify_service(info, service, network, removing)
            if persistent:
                check_persistence(info, service, project)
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
    for mount in info["Mounts"]:
        if mount["Type"] == "volume" and not expected_volume(mount, service, info["Labels"][owner_label]):
            fail("Unexpected Docker volume on " + service)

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
        # and membership checks, but let reset remove this failed startup.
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

def start_dependencies(dev = False):
    # The first emulator creates the declared bridge. Both emulators join it.
    project = "hello" + common.run(["openssl", "rand", "-hex", "8"])

    fs.write_file(common.root + "project", project)
    if dev:
        fs.write_file(common.root + "dev", project)
    for service in data_paths:
        name = volume_name(project, service)
        docker_step("Preparing storage for " + service, [
            "volume", "create", "--label", owner_label + "=" + project, name,
        ])
        verify_volume(project, name)

    native("gitea", "up")
    native("atlantis-aws", "up")
    inspect_stack(project, require_gitea = True, persistent = True)
    return project

def network_ids(name):
    return docker_step(None, [
        "network", "ls", "--no-trunc", "-q", "--filter", "name=^" + name + "$",
    ]).splitlines()

def _progress(title, action):
    if hasattr(ui, "spin"):
        return ui.spin(title, action)
    return action()

# Keep the two emulator data directories on run-specific Docker volumes.
# Atlantis keeps its checkout and saved plans in its stopped container.
data_paths = {"gitea": "/data", "atlantis-aws": "/app/data"}

def volume_name(project, service):
    return network_name(project) + "-" + service

def expected_volume(mount, service, project):
    return (
        service in data_paths and mount["Type"] == "volume" and
        mount["Destination"] == data_paths[service] and
        mount["Name"] == volume_name(project, service)
    )

def verify_volume(project, name):
    owner = docker_step(None, [
        "volume", "inspect", "--format", '{{index .Labels "atlantis.owner"}}', name,
    ])
    if owner != project:
        fail("Refusing to use a volume from a different stack")

def check_persistence(info, service, project):
    if info["AutoRemove"]:
        fail("The demo cannot safely stop an auto-removed container")

    if service in data_paths and not any([expected_volume(m, service, project) for m in info["Mounts"]]):
        (errors.build("This older demo uses temporary storage.")
            .with_hint("Keep it running to preserve its data. Use `atmos atlantis up --reset` only to discard it.")
            .fail())

    # Effective bindings disappear when stopped. Check the saved configuration
    # before allowing Docker to publish any port again.
    expected = {}
    if service == "gitea":
        expected = {"3000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "3002"}]}
    elif service == "atlantis":
        expected = {"4141/tcp": [{"HostIp": "127.0.0.1", "HostPort": "4141"}]}
    if info["PublishAll"] or (info["Bindings"] or {}) != expected:
        fail("Unexpected port configuration on " + service)

def _saved_services(project):
    _, owned = inspect_stack(project, persistent = True)
    if len(owned) != len(services):
        (errors.build("The local Atlantis stack is incomplete.")
            .with_hint("Use `atmos atlantis up --reset` to discard it and start fresh.")
            .fail())

    for service in data_paths:
        verify_volume(project, volume_name(project, service))
    return owned

def stop_services(project):
    owned = _saved_services(project)
    running = discover(None, ["--filter", "status=running"])
    for service in ["atlantis", "atlantis-aws", "gitea"]:
        if running.get(service) == owned[service]:
            docker_step("Stopping " + service, ["stop", owned[service]])

    if discover(None, ["--filter", "status=exited"]) != owned:
        fail("The local services did not stop cleanly")
    flag = " --dev" if runner_image(common.root, project) == "atmos-atlantis:dev" else ""
    ui.success("Demo stopped. Run atmos atlantis up" + flag + " to resume.")

def resume(project):
    running = discover(None, ["--filter", "status=running"])
    if len(running) == len(services):
        inspect_stack(project, require_browser = True)
        return False

    owned = _saved_services(project)
    for service in ["gitea", "atlantis-aws", "atlantis"]:
        if service not in running:
            if discover(None).get(service) != owned[service]:
                fail("The saved service changed before restart")
            native(service, "up")

    if discover(None) != owned:
        fail("The saved demo containers changed during startup")
    return True

def _remove_volumes(project):
    existing = docker_step(None, ["volume", "ls", "-q"]).splitlines()
    for service in data_paths:
        name = volume_name(project, service)
        if name in existing:
            verify_volume(project, name)
            docker_step("Removing storage for " + service, ["volume", "rm", name])

def remove_services(project):
    for service, label in [("atlantis", "Atlantis"), ("atlantis-aws", "Floci"), ("gitea", "Gitea")]:
        removed = _progress("Stopping " + label, lambda: _stop_service(project, service))
        if removed == None:
            break
        if removed:
            ui.success("Stopped " + label)

    if discover(None) or network_ids(network_name(project)):
        fail("Refusing to remove data before service cleanup finishes")
    _remove_volumes(project)
    _progress("Verifying cleanup", lambda: _verify_removed(project))
    ui.success("Stack removed: 0 containers, 0 networks, 0 volumes")

def _stop_service(project, service):
    # Atmos removes the bridge with its last member. An interrupted run may
    # already have reached that point, but still needs final verification.
    if not network_ids(network_name(project)):
        return None

    # Recheck ownership immediately before each destructive operation.
    network, owned = inspect_stack(project, removing = True)
    marker = common.root + "pending-bridge"
    final = None
    if fs.exists(marker):
        receipt = fs.read_file(marker).split(":")
        if len(receipt) != 2 or receipt[0] != network["Id"] or receipt[1] not in services:
            fail("The bridge or final service changed during cleanup")
        final = receipt[1]
        if owned and (len(owned) != 1 or final not in owned):
            fail("The remaining service changed during cleanup")
    if service not in owned:
        if not owned:
            members = docker_step(None, [
                "container", "ls", "-aq", "--filter", "label=tools.atmos.managed-network=" + network["Id"],
            ])
            if members or network["Containers"] or discover(None):
                fail("The bridge still has members")
            # Native down retries the final service's pending bridge receipt.
            if final:
                native(final, "down")
            elif fs.exists(common.root + "ready"):
                fail("Missing final service receipt for a saved demo")
            else:
                # Startup stopped before the first member. Include stopped and
                # externally attached containers that lack Atmos labels.
                bridge_id = network["Id"]
                if not regex.search("^[0-9a-f]{64}$", bridge_id):
                    fail("Invalid bridge identity")
                if docker_step(None, ["container", "ls", "-aq", "--filter", "network=" + bridge_id]):
                    fail("The bridge still has members")
                current = inspect_network(project, None)
                if current["Id"] != bridge_id or current["Containers"]:
                    fail("The bridge changed during cleanup")
                docker_step(None, ["network", "rm", bridge_id])
            return None
        return False

    if len(owned) == 1 and not final:
        fs.write_file(marker, network["Id"] + ":" + service)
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
