load("../cast_checks.star", "load_text", "strip_ansi", "assert_no_experimental", "assert_colored", "assert_no_error_output", "assert_no_local_paths")

def validate():
    text = load_text("../../website/static/casts/examples/demo-atlantis/repo-config.cast")
    assert_no_experimental(text)
    assert_no_error_output(text)
    assert_no_local_paths(text)
    lines = strip_ansi(text).splitlines()
    generate = "> atmos atlantis generate repo-config"
    full = "✓ Generated atlantis.yaml with 2 projects."
    selected = "✓ Generated atlantis.yaml with 1 project."
    show = "> grep -E 'name:|run:' atlantis.yaml"
    show_selected = "> grep 'name:' atlantis.yaml"
    steps = [generate, full, show, generate + " --label=atlantis:true", selected, show_selected]
    for step in steps:
        if len([line for line in lines if line == step]) != 1:
            fail("expected exactly one {!r} in the Atlantis cast".format(step))
    positions = [lines.index(step) for step in steps]
    if positions != sorted(positions):
        fail("each generation must report its project count before grep")
    assert_colored(text, full)
    assert_colored(text, selected)

    config = "\n".join(lines[positions[2] + 1:positions[3]])
    for stack in ["demo", "qa"]:
        for needle in [
            "name: " + stack + "-hello",
            'atmos terraform plan hello -s {} -input=false -out="$PLANFILE"'.format(stack),
            'atmos terraform apply hello -s {} --planfile "$PLANFILE"'.format(stack),
        ]:
            if needle not in config:
                fail("demo-atlantis cast missing {!r}".format(needle))
    names = [line.strip() for line in lines[positions[-1] + 1:] if "name:" in line]
    if names != ["- name: demo-hello"]:
        fail("demo-atlantis cast must show only demo-hello after label selection")

validate()
