package android

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/workspace"
	"github.com/spf13/cobra"
)

// CreateImageOpts holds flags for `kia android create-image`.
type CreateImageOpts struct {
	Mode       string // debian (default) or initramfs
	Arch       string
	Output     string
	Busybox    string
	ReproBin   string
	SourceDir  string
	Profile    string
	ModulesDir string
	Modules    []string
}

func (t *Platform) newCreateImageCommand(rt *platform.Runtime) *cobra.Command {
	o := &CreateImageOpts{}
	cmd := &cobra.Command{
		Use:   "create-image [flags]",
		Short: "Check or build a Debian rootfs reuse path or lightweight BusyBox+GKI initramfs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return t.runCreateImage(cmd, rt, o)
		},
	}

	fs := cmd.Flags()
	fs.SetNormalizeFunc(platform.NormalizeAliases(map[string]string{
		"source": "sourcedir",
		"dist":   "modules-dir",
	}))
	fs.StringVar(&o.Mode, "mode", "debian", "image mode: debian (reuse/verify Debian rootfs) or initramfs (pack BusyBox + GKI .ko cpio.gz)")
	fs.StringVar(&o.Arch, "arch", workspace.HostArch(), "target architecture: x86_64/amd64, arm64/aarch64, or arm")
	fs.StringVar(&o.Output, "output", "", "output initramfs path when -mode initramfs (default: .workdir/image/android/initramfs.cpio.gz)")
	fs.StringVar(&o.Busybox, "busybox", "", "static busybox binary for -mode initramfs (defaults to busybox in PATH)")
	fs.StringVar(&o.ReproBin, "repro", "", "optional static ELF reproducer embedded at /bin/repro in -mode initramfs")
	fs.StringVar(&o.SourceDir, "sourcedir", "", "Android kernel repo root for resolving -module names (alias: -source)")
	fs.StringVar(&o.Profile, "profile", "gki", "Kleaf profile used to locate dist when packing -mode initramfs")
	fs.StringVar(&o.ModulesDir, "modules-dir", "", "directory containing GKI .ko modules for -mode initramfs (alias: -dist)")
	fs.StringArrayVar(&o.Modules, "module", nil, "GKI .ko module path or filename to embed and insmod in -mode initramfs (repeatable)")
	return cmd
}

func (t *Platform) runCreateImage(cmd *cobra.Command, rt *platform.Runtime, o *CreateImageOpts) error {
	archInfo, err := NormalizeArch(o.Arch)
	if err != nil {
		return err
	}
	paths := t.DefaultPaths(rt.Workspace)

	switch strings.ToLower(strings.TrimSpace(o.Mode)) {
	case "", "debian":
		if isRegularFile(paths.ImagePath) && isRegularFile(paths.SSHKey) {
			fmt.Fprintf(rt.Stdout, "[create-image] reusing Debian rootfs: %s\n", paths.ImagePath)
			fmt.Fprintf(rt.Stdout, "[create-image] reusing SSH key:       %s\n", paths.SSHKey)
			return nil
		}
		if rt.DryRun {
			fmt.Fprintf(rt.Stdout, "[dry-run] Debian rootfs missing (%s); run 'kia linux create-image -arch %s'\n", paths.ImagePath, archInfo.QEMU)
			return nil
		}
		return proc.UsageError("Debian rootfs %q (or SSH key %q) does not exist; create it once with 'kia linux create-image -arch %s' so Android server builds reuse it directly",
			paths.ImagePath, paths.SSHKey, archInfo.QEMU)
	case "initramfs":
		return t.createBusyboxInitramfs(cmd, rt, o, paths, archInfo)
	default:
		return proc.UsageError("unsupported -mode %q (expected debian or initramfs)", o.Mode)
	}
}

func (t *Platform) createBusyboxInitramfs(
	cmd *cobra.Command,
	rt *platform.Runtime,
	o *CreateImageOpts,
	paths platform.Paths,
	archInfo ArchInfo,
) error {
	outPath := o.Output
	if outPath == "" {
		outPath = rt.Workspace.ImageDir("android", "initramfs.cpio.gz")
	}

	busyboxPath := o.Busybox
	if busyboxPath == "" {
		if p, err := exec.LookPath("busybox"); err == nil {
			busyboxPath = p
		}
	}
	if busyboxPath == "" || (!rt.DryRun && !isExecutableFile(busyboxPath)) {
		return proc.UsageError("static busybox binary required for -mode initramfs (pass -busybox or install busybox-static)")
	}

	if o.ReproBin != "" && !isRegularFile(o.ReproBin) {
		return proc.UsageError("reproducer binary %q does not exist", o.ReproBin)
	}

	modPaths, err := resolveModulePaths(&ExecOpts{
		SourceDir:  o.SourceDir,
		Profile:    o.Profile,
		ModulesDir: o.ModulesDir,
		Modules:    o.Modules,
	}, paths, archInfo)
	if err != nil {
		return err
	}

	initScript := buildInitramfsInitScript(modPaths, o.ReproBin != "")
	if rt.DryRun {
		fmt.Fprintf(rt.Stdout, "[dry-run] pack BusyBox initramfs -> %s (busybox=%s, modules=%d, repro=%t)\n",
			outPath, busyboxPath, len(modPaths), o.ReproBin != "")
		return nil
	}

	stageDir, err := os.MkdirTemp("", "kia-android-initramfs-*")
	if err != nil {
		return fmt.Errorf("create initramfs staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	for _, d := range []string{"bin", "dev", "proc", "sys", "tmp", "lib/modules"} {
		if err := os.MkdirAll(filepath.Join(stageDir, d), 0o755); err != nil {
			return err
		}
	}

	dstBusybox := filepath.Join(stageDir, "bin", "busybox")
	if err := copyFileBytes(busyboxPath, dstBusybox); err != nil {
		return fmt.Errorf("copy busybox: %w", err)
	}
	if err := os.Chmod(dstBusybox, 0o755); err != nil {
		return err
	}
	for _, applet := range []string{"sh", "mount", "mdev", "insmod", "mkdir", "chmod", "poweroff", "sleep", "dmesg"} {
		if err := os.Symlink("busybox", filepath.Join(stageDir, "bin", applet)); err != nil {
			return err
		}
	}

	for _, mp := range modPaths {
		dst := filepath.Join(stageDir, "lib", "modules", filepath.Base(mp))
		if err := copyFileBytes(mp, dst); err != nil {
			return fmt.Errorf("copy module %q: %w", mp, err)
		}
	}

	if o.ReproBin != "" {
		dstRepro := filepath.Join(stageDir, "bin", "repro")
		if err := copyFileBytes(o.ReproBin, dstRepro); err != nil {
			return fmt.Errorf("copy repro binary: %w", err)
		}
		if err := os.Chmod(dstRepro, 0o755); err != nil {
			return err
		}
	}

	initPath := filepath.Join(stageDir, "init")
	if err := os.WriteFile(initPath, []byte(initScript), 0o755); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	outAbs, err := realPathAbs(outPath)
	if err != nil {
		return err
	}

	packCmd := fmt.Sprintf("find . -print0 | cpio --null -ov --format=newc | gzip -9 > %s", shellQuoteArg(outAbs))
	if err := rt.Runner.Run(cmd.Context(), proc.CmdSpec{
		Name: "sh",
		Args: []string{"-c", packCmd},
		Dir:  stageDir,
	}); err != nil {
		return err
	}

	fmt.Fprintf(rt.Stdout, "[create-image] initramfs: %s\n", outAbs)
	return nil
}

func buildInitramfsInitScript(modPaths []string, hasRepro bool) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("set -u\n")
	b.WriteString("export PATH=/bin:/sbin:/usr/bin:/usr/sbin\n")
	b.WriteString("mount -t proc proc /proc\n")
	b.WriteString("mount -t sysfs sysfs /sys\n")
	b.WriteString("mount -t tmpfs dev /dev\n")
	b.WriteString("mdev -s\n")
	b.WriteString("mkdir -p /dev/binderfs\n")
	b.WriteString("mount -t binder binder /dev/binderfs 2>/dev/null || true\n")
	for _, mp := range modPaths {
		fmt.Fprintf(&b, "insmod /lib/modules/%s || true\n", filepath.Base(mp))
	}
	b.WriteString("mdev -s\n")
	if hasRepro {
		b.WriteString("/bin/repro\n")
		b.WriteString("echo \"[kia-init] repro exited with status $?\"\n")
		b.WriteString("poweroff -f\n")
	} else {
		b.WriteString("exec /bin/sh\n")
	}
	return b.String()
}
