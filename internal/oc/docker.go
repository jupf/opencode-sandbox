package oc

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// Docker drives the docker CLI. Using the CLI (instead of the Docker SDK)
// keeps Docker Desktop contexts, DOCKER_HOST and registry logins working
// exactly as for the user's own docker commands.
type Docker struct {
	Path   string
	Stdout io.Writer
	Stderr io.Writer
	// Desktop: docker runs in a virtual machine of its own (Docker Desktop).
	// There the localhost of the computer is behind the name
	// host.docker.internal, "host" networking would be the VM, and what
	// docker changes in the kernel does not touch the computer.
	Desktop bool
}

// FindDocker locates the docker CLI and checks that the daemon answers.
func FindDocker(stdout, stderr io.Writer) (*Docker, error) {
	p, err := exec.LookPath("docker")
	if err != nil {
		return nil, dockerMissing
	}
	d := &Docker{Path: p, Stdout: stdout, Stderr: stderr}
	if err := d.askEngine(); err != nil {
		return nil, err
	}
	return d, nil
}

// askEngine checks that the daemon answers and runs Linux containers, and
// sets Desktop. One call for both: every `docker info` also starts each
// plugin of the CLI.
func (d *Docker) askEngine() error {
	out, err := d.Output(false, "info", "--format", "{{.OSType}}|{{.OperatingSystem}}")
	if err != nil {
		return dockerDown
	}
	ostype, system, _ := strings.Cut(strings.TrimSpace(out), "|")
	if ostype != "" && ostype != "linux" {
		return note("docker runs %s containers", ostype).do("switch Docker Desktop to Linux containers")
	}
	d.Desktop = strings.Contains(system, "Docker Desktop")
	return nil
}

// Run runs docker with output going to the user.
func (d *Docker) Run(args ...string) error {
	cmd := exec.Command(d.Path, args...)
	cmd.Stdout, cmd.Stderr = d.Stdout, d.Stderr
	return wrap(args, cmd.Run())
}

// RunInput runs docker with stdin from r and output going to the user.
func (d *Docker) RunInput(r io.Reader, args ...string) error {
	cmd := exec.Command(d.Path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r, d.Stdout, d.Stderr
	return wrap(args, cmd.Run())
}

// OutputInput runs docker with stdin from r and returns stdout and stderr.
func (d *Docker) OutputInput(r io.Reader, args ...string) (string, error) {
	cmd := exec.Command(d.Path, args...)
	var out bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r, &out, &out
	err := cmd.Run()
	return out.String(), wrap(args, err)
}

// Output runs docker and returns stdout (stderr is merged when combined).
func (d *Docker) Output(combined bool, args ...string) (string, error) {
	cmd := exec.Command(d.Path, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if combined {
		cmd.Stderr = &out
	}
	err := cmd.Run()
	return out.String(), wrap(args, err)
}

// Quiet runs docker and discards all output.
func (d *Docker) Quiet(args ...string) error {
	return wrap(args, exec.Command(d.Path, args...).Run())
}

// Running reports whether a container is running.
func (d *Docker) Running(name string) bool {
	out, err := d.Output(false, "inspect", "-f", "{{.State.Running}}", name)
	return err == nil && strings.TrimSpace(out) == "true"
}

// Exists reports whether an object (image, network, container) exists.
func (d *Docker) Exists(kind, name string) bool {
	return d.Quiet(kind, "inspect", name) == nil
}

func wrap(args []string, err error) error {
	if err == nil {
		return nil
	}
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	return fmt.Errorf("docker %s: %w", sub, err)
}
