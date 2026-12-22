# Files shared by the demo commands and the disposable Gitea checkout.

root = ".atmos/atlantis/"
repo = "/repos/author/hello"
seed = root + "seed"
stack = "stacks/deploy/demo.yaml"

# Command output and progress

def run(args, data = None, env = {}, directory = ".", title = ""):
    # Give external work a live spinner. Only short local file operations are silent.
    clean = [
        "env", "-i",
        "PATH=" + os.getenv("PATH"),
        "HOME=" + os.getenv("HOME", ""),
        "ATMOS_CHECK_FOR_UPDATES=false",
        "ATMOS_TELEMETRY_ENABLED=false",
        "AWS_EC2_METADATA_DISABLED=true",
        "GIT_CONFIG_GLOBAL=/dev/null",
        "GIT_CONFIG_NOSYSTEM=1",
    ]

    command = clean + [key + "=" + value for key, value in env.items()] + args
    # An outer progress indicator owns the terminal when title is None.
    if title == "" and args[0] not in ["base64", "chmod", "cp", "git", "mv", "openssl"]:
        title = "Running `{}`".format(args[0].split("/")[-1])
    if title:
        return spin(title, command, data, directory)

    result = exec.run(
        command,
        stdin = data,
        working_directory = directory,
        output = "capture",
        check = False,
    )
    if result.exit_code:
        fail("{} failed (exit {})".format(args[0], result.exit_code))
    return result.stdout.strip()

def spin(title, command, data, directory):
    # Use the Atmos spinner without streaming credentials, state or API bodies.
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

def current(directory):
    # Read the run identifier that ties local files to the running services.
    marker = directory + "project"
    return fs.read_file(marker) if fs.exists(directory) and fs.exists(marker) else None
