package sandbox

import (
	"context"
	"errors"
	"strings"
)

type imageKind string

const (
	imageEnvironment imageKind = "environment"
	imageNamed       imageKind = "named"
	imageRegistry    imageKind = "registry"
	imageUbuntu      imageKind = "ubuntu"
	imageDockerfile  imageKind = "dockerfile"
)

// Image is what a sandbox boots from: Coding is the default environment,
// FromRegistry is a registry image you Build into a named template, and Named
// is a template you saved.
//
// Only those work today. The other environments, Ubuntu, FromDockerfile and
// the builder steps (AptInstall, PipInstall, Run, WithHarness) describe an
// image nothing can build yet: they exist so code reads the same, and using
// one fails with an *UnsupportedError.
type Image struct {
	kind  imageKind
	ref   string
	steps []string
}

// Coding is the default environment, with the coding toolchain.
func Coding() Image { return Image{kind: imageEnvironment, ref: "coding"} }

// Interpreter is the code interpreter environment. It does not exist yet.
func Interpreter() Image { return Image{kind: imageEnvironment, ref: "interpreter"} }

// Browser is the browser environment. It does not exist yet.
func Browser() Image { return Image{kind: imageEnvironment, ref: "browser"} }

// AppBuilder is the app builder environment. It does not exist yet.
func AppBuilder() Image { return Image{kind: imageEnvironment, ref: "app-builder"} }

// Desktop is the desktop environment. It does not exist yet.
func Desktop() Image { return Image{kind: imageEnvironment, ref: "desktop"} }

// Ubuntu is an Ubuntu base image. It needs the image builder, which does not
// exist yet.
func Ubuntu(version string) Image { return Image{kind: imageUbuntu, ref: version} }

// FromRegistry is an OCI image in a public registry or DigitalOcean Container
// Registry. Pin the digest. Build it into a named template before use.
func FromRegistry(ref string) Image { return Image{kind: imageRegistry, ref: ref} }

// FromDockerfile builds from a Dockerfile. It needs the image builder, which
// does not exist yet.
func FromDockerfile(path string) Image { return Image{kind: imageDockerfile, ref: path} }

// Named is a template you already saved, by name.
func Named(name string) Image { return Image{kind: imageNamed, ref: name} }

// AptInstall adds an apt-install builder step. It does not work yet.
func (i Image) AptInstall(packages ...string) Image { return i.step("apt-install", packages) }

// PipInstall adds a pip-install builder step. It does not work yet.
func (i Image) PipInstall(packages ...string) Image { return i.step("pip-install", packages) }

// Run adds a shell command builder step. It does not work yet.
func (i Image) Run(command string) Image { return i.step("run", []string{command}) }

// WithHarness adds a harness to the image. It does not work yet.
func (i Image) WithHarness(harness string) Image { return i.step("with-harness", []string{harness}) }

func (i Image) step(name string, args []string) Image {
	i.steps = append(append([]string{}, i.steps...), name+" "+strings.Join(args, " "))
	return i
}

// resolve returns the template name to create from. An empty name means the
// default template.
func (i Image) resolve() (string, error) {
	if len(i.steps) > 0 {
		return "", unsupported("an image with builder steps (%s) needs the image builder, which is not built yet", i.steps[0])
	}
	switch i.kind {
	case imageNamed:
		if strings.TrimSpace(i.ref) == "" {
			return "", errors.New("sandbox: Named: the name must not be empty")
		}
		return i.ref, nil
	case imageEnvironment:
		if i.ref == "coding" {
			return "", nil
		}
		return "", unsupported("the %q environment does not exist yet: only \"coding\" does", i.ref)
	case imageRegistry:
		return "", unsupported("a registry image has to be built first: call Build(ctx, client, name), then use Named(name)")
	case imageUbuntu:
		return "", unsupported("Ubuntu needs the image builder, which is not built yet")
	case imageDockerfile:
		return "", unsupported("FromDockerfile needs the image builder, which is not built yet")
	}
	return "", errors.New("sandbox: the Image is empty")
}

// BuildOptions are the options for Image.Build. Every field is optional.
type BuildOptions struct {
	// BaseTemplate to rebase the image onto. Defaults to DefaultTemplate.
	BaseTemplate string
	// Wait sets the timeout and poll interval of the wait for the build.
	Wait *WaitOptions
}

// Build saves a registry image as a named template and waits for the build.
// A failed build returns a *BuildError. Only FromRegistry with no builder
// steps can build today.
func (i Image) Build(ctx context.Context, c *Client, name string, opts *BuildOptions) (*Template, error) {
	if i.kind != imageRegistry || len(i.steps) > 0 {
		return nil, unsupported("Image.Build: only FromRegistry with no builder steps can build today")
	}
	if opts == nil {
		opts = &BuildOptions{}
	}
	t, err := c.CreateTemplate(ctx, &TemplateParams{Name: name, BaseTemplate: opts.BaseTemplate, SourceOCIRef: i.ref})
	if err != nil {
		return nil, err
	}
	if err := t.WaitUntilReady(ctx, opts.Wait); err != nil {
		return nil, err
	}
	return t, nil
}

// ListImages lists your team's saved images, which are its custom templates.
func (c *Client) ListImages(params *ListTemplatesParams) *Pages[*Template] {
	return c.ListTemplates(params)
}
