package posix

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/fsx"
)

// FileProvisioner applies file-provision rules to the local filesystem.
type FileProvisioner struct{}

// Provision applies each FileProvision rule to its target file.
func (FileProvisioner) Provision(files []domain.FileProvision) error { return ProvisionFiles(files) }

// ProvisionFiles applies each FileProvision rule to its target file on the
// local filesystem.
func ProvisionFiles(files []domain.FileProvision) error {
	for _, fp := range files {
		if err := provisionFile(fp); err != nil {
			return fmt.Errorf("provision file %q: %w", fp.Path, err)
		}
	}
	return nil
}

// provisionFile applies a single FileProvision rule.
func provisionFile(fp domain.FileProvision) error {
	if fp.Path == "" {
		return errors.New("FileProvision.Path is required")
	}
	ec := newEnvContext(os.Environ())
	if !envConditionMet(fp.When, ec.index) {
		return nil
	}

	baseTarget := expandEnvVars(fp.Path, nil)
	perm := &filePerm{perm: fp.Permission, owner: fp.Owner}

	// CreateOnly: skip if the target already exists (don't clobber user configs).
	if fp.CreateOnly {
		if _, err := os.Stat(baseTarget); err == nil {
			return nil
		}
	}

	// ProcessFunc takes full control of file processing.
	if fp.ProcessFunc != nil {
		editor := newFileEditor(baseTarget)
		if err := fp.ProcessFunc(editor, ec.environ); err != nil {
			return err
		}
		return perm.apply(baseTarget)
	}

	// ContentFunc generates the entire file content.
	if fp.ContentFunc != nil {
		editor := newFileEditor(baseTarget)
		content, err := fp.ContentFunc(editor, ec.environ)
		if err != nil {
			return err
		}
		writePerm := fp.Permission
		if writePerm == 0 {
			writePerm = 0o644
		}
		if _, err := fsx.WriteFile(baseTarget, []byte(content), writePerm); err != nil {
			return err
		}
		return perm.apply(baseTarget)
	}

	// Every operation edits one in-memory doc; the file is read once and
	// written once when the rule completes.
	doc := &fileDoc{path: fp.Path}
	for _, op := range fp.Operations {
		if !envConditionMet(op.When, ec.index) {
			continue
		}
		if op.FromEnv != "" && op.FromEnvPattern != "" {
			return errors.New("FromEnv and FromEnvPattern are mutually exclusive")
		}
		if op.Type == domain.FileOpCopy {
			// A copy reads its source from disk; flush pending edits first so a
			// source that is this target sees them, as sequential writes would.
			if err := doc.write(); err != nil {
				return err
			}
		}
		if err := applyOp(doc, op, perm, ec); err != nil {
			return err
		}
	}
	if err := doc.write(); err != nil {
		return err
	}

	// For static paths (no per-source interpolation), apply Permission/Owner once.
	// FileOpCopy with ${value} paths applies them per-file inside applyOp.
	if !strings.Contains(fp.Path, "${") {
		if err := perm.apply(baseTarget); err != nil {
			return err
		}
	}
	return nil
}

// filePerm applies a rule's permission and owner to targets, resolving the
// owner spec once for the whole rule instead of per target.
type filePerm struct {
	perm   os.FileMode
	owner  string
	cached fsx.Owner
	has    bool
}

func (p *filePerm) apply(target string) error {
	if p.perm != 0 {
		if err := os.Chmod(target, p.perm); err != nil {
			return err
		}
	}
	if p.owner == "" {
		return nil
	}
	if !p.has {
		o, err := fsx.ResolveOwner(p.owner)
		if err != nil {
			return err
		}
		p.cached = o
		p.has = true
	}
	return p.cached.Apply(target)
}
