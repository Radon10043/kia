package android

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Radon10043/kia/pkg/image"
	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/qemu"
	"github.com/Radon10043/kia/pkg/workspace"
	"github.com/spf13/cobra"
)

// QEMUOpts holds all flags for `kia android qemu`.
type QEMUOpts struct {
	platform.CommonQEMUOpts
	Backend    string // qemu (default) or cuttlefish
	SourceDir  string
	Kernel     string
	DistDir    string
	Profile    string
	Arch       string
	Storage    string // virtio (default for server), usb (xhci+usb-storage), nvme
	NIC        string // virtio (default), e1000
	Disks      []string
	Initrd     string
	GDB        bool
	GDBPort    int
	Freeze     bool
	KASLR      bool
	Cmdline    []string
	RawCmdline string
	NoRestrict bool

	// Cuttlefish options (when -backend cuttlefish)
	CVDBin   string
	CVDHome  string
	Instance int
}

func (t *Platform) newQEMUCommand(rt *platform.Runtime) *cobra.Command {
	ports := t.DefaultPorts()
	o := &QEMUOpts{}
	cmd := &cobra.Command{
		Use:   "qemu [flags] [-- EXTRA_VM_ARGS...]",
		Short: "Boot an Android GKI kernel under QEMU (default) or Cuttlefish",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, extra, err := splitPositionalAndExtra(cmd, args, 0)
			if err != nil {
				return err
			}
			return t.runQEMU(cmd, rt, o, extra)
		},
	}

	fs := cmd.Flags()
	fs.SetNormalizeFunc(platform.NormalizeAliases(map[string]string{
		"port":    "ssh-port",
		"cpu":     "smp",
		"scratch": "disk",
		"append":  "cmdline",
		"source":  "sourcedir",
		"outdir":  "dist",
	}))

	platform.BindCommonQEMUFlags(fs, &o.CommonQEMUOpts, platform.CommonQEMUOpts{
		SSHPort:     ports.SSH,
		QMPPort:     ports.QMP,
		MonitorPort: ports.Monitor,
		MemMB:       2048,
		SMP:         2,
	})
	fs.StringVar(&o.Backend, "backend", "qemu", "VM backend: qemu (default) or cuttlefish")
	fs.StringVar(&o.SourceDir, "sourcedir", "", "Android kernel repo root (alias: -source)")
	fs.StringVar(&o.Kernel, "kernel", "", "kernel image file (bzImage/Image) or dist/repo directory")
	fs.StringVar(&o.DistDir, "dist", "", "Kleaf dist directory containing bzImage/Image (alias: -outdir)")
	fs.StringVar(&o.Profile, "profile", "server", "Kleaf build profile used when auto-locating dist: server, gki, kernel")
	fs.StringVar(&o.Arch, "arch", workspace.HostArch(), "target arch: x86_64/amd64, arm64/aarch64, or arm")
	fs.StringVar(&o.Storage, "storage", "virtio", "root disk bus: virtio (server profile), usb (pure GKI xHCI), or nvme")
	fs.StringVar(&o.NIC, "nic", "virtio", "network device: virtio (server profile) or e1000")
	fs.StringArrayVar(&o.Disks, "disk", nil, "extra raw/qcow2 disk image (repeatable; alias: -scratch)")
	fs.StringVar(&o.Initrd, "initrd", "", "optional initramfs image (e.g. GKI initramfs.img or BusyBox initrd)")
	fs.BoolVar(&o.GDB, "gdb", false, "enable GDB stub on port 1234 (adds nokaslr unless -kaslr)")
	fs.IntVar(&o.GDBPort, "gdb-port", 0, "enable GDB stub on TCP port, 0 to disable")
	fs.BoolVar(&o.Freeze, "freeze", false, "freeze CPU at startup waiting for GDB (-S)")
	fs.BoolVar(&o.KASLR, "kaslr", false, "keep KASLR enabled even when GDB stub is active")
	fs.StringArrayVar(&o.Cmdline, "cmdline", nil, "extra kernel cmdline parameters (repeatable; alias: -append)")
	fs.StringVar(&o.RawCmdline, "raw-cmdline", "", "replace full default -append kernel command line")
	fs.BoolVar(&o.NoRestrict, "no-restrict", false, "disable user-net restrict=on (allow guest outbound network)")

	// Cuttlefish backend options
	fs.StringVar(&o.CVDBin, "cvd-bin", "launch_cvd", "Cuttlefish launch_cvd binary (for -backend cuttlefish)")
	fs.StringVar(&o.CVDHome, "cvd-home", "", "Cuttlefish HOME/instance workspace directory")
	fs.IntVar(&o.Instance, "instance", 1, "Cuttlefish base_instance_num (for -backend cuttlefish)")

	return cmd
}

// DiskSpec holds a resolved extra disk image path and detected QEMU format.
type DiskSpec struct {
	Path   string
	Format string
}

// ResolvedQEMU holds fully resolved Android QEMU inputs prior to building CLI args.
type ResolvedQEMU struct {
	ArchInfo    ArchInfo
	QEMUBin     string
	KernelImage string
	RootImage   string
	RootFormat  string
	ExtraDisks  []DiskSpec
	InitrdPath  string
	EnableKVM   bool
	LogPath     string
}

func defaultRootDev(storage string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(storage)) {
	case "", "virtio":
		return "/dev/vda", nil
	case "usb":
		return "/dev/sda", nil
	case "nvme":
		return "/dev/nvme0n1", nil
	default:
		return "", proc.UsageError("unsupported -storage value %q (expected virtio, usb, or nvme)", storage)
	}
}

// BuildQEMUArgs constructs exact QEMU command arguments for Android GKI kernels
// across x86_64, aarch64, and arm.
func BuildQEMUArgs(o *QEMUOpts, res ResolvedQEMU, extraArgs []string) ([]string, error) {
	rootDev, err := defaultRootDev(o.Storage)
	if err != nil {
		return nil, err
	}

	nicMode := strings.ToLower(strings.TrimSpace(o.NIC))
	if nicMode == "" {
		nicMode = "virtio"
	}
	if nicMode != "virtio" && nicMode != "e1000" {
		return nil, proc.UsageError("unsupported -nic value %q (expected virtio or e1000)", o.NIC)
	}

	gdbPort := o.GDBPort
	if o.GDB && gdbPort == 0 {
		gdbPort = 1234
	}

	var cmdline string
	if o.RawCmdline != "" {
		cmdline = o.RawCmdline
	} else {
		var parts []string
		if res.RootImage != "" {
			// Keep classic eth0 naming so Debian rootfs /etc/network/interfaces
			// brings up SSH regardless of virtio/PCI slot assignment.
			parts = append(parts, "root="+rootDev, "net.ifnames=0")
		}
		// GKI sets CONFIG_SERIAL_8250_RUNTIME_UARTS=0 while enabling 32 UARTs;
		// passing 8250.nr_uarts=4 unlocks ttyS0 without modifying gki_defconfig.
		if res.ArchInfo.QEMU == "x86_64" {
			parts = append(parts, "8250.nr_uarts=4")
		}
		parts = append(parts, "console="+res.ArchInfo.Console, "ftrace_dump_on_oops")
		if gdbPort != 0 && !o.KASLR {
			parts = append(parts, "nokaslr")
		}
		parts = append(parts, o.Cmdline...)
		cmdline = strings.Join(parts, " ")
	}

	smpSpec := fmt.Sprintf("%d", o.SMP)
	if res.ArchInfo.QEMU == "x86_64" && o.SMP == 2 {
		smpSpec = "2,sockets=2,cores=1,threads=1"
	}

	args := []string{
		"-m", fmt.Sprintf("%d", o.MemMB),
		"-smp", smpSpec,
		"-display", "none",
		"-serial", "stdio",
		"-no-reboot",
	}

	if o.QMPPort != 0 {
		args = append(args,
			"-chardev", fmt.Sprintf("socket,id=QMP,server=on,wait=off,host=127.0.0.1,port=%d", o.QMPPort),
			"-mon", "chardev=QMP,mode=control",
		)
	}
	if o.MonitorPort != 0 {
		args = append(args,
			"-chardev", fmt.Sprintf("socket,id=HMP,server=on,wait=off,host=127.0.0.1,port=%d", o.MonitorPort),
			"-mon", "chardev=HMP,mode=readline",
		)
	}
	if gdbPort != 0 {
		args = append(args, "-gdb", fmt.Sprintf("tcp:127.0.0.1:%d", gdbPort))
	}
	if o.Freeze {
		args = append(args, "-S")
	}

	netdev := "user,id=net0"
	if !o.NoRestrict {
		netdev += ",restrict=on"
	}
	if o.SSHPort != 0 {
		netdev += fmt.Sprintf(",hostfwd=tcp:127.0.0.1:%d-:22", o.SSHPort)
	}

	nicDev := "virtio-net-pci,netdev=net0"
	if nicMode == "e1000" {
		nicDev = "e1000,netdev=net0"
	}

	switch res.ArchInfo.QEMU {
	case "x86_64":
		args = append(args, "-device", "virtio-rng-pci")
		if res.EnableKVM {
			args = append(args, "-enable-kvm", "-cpu", "host,migratable=off")
		} else {
			args = append(args, "-cpu", "qemu64,+smep,+smap")
		}
		args = append(args, "-device", nicDev, "-netdev", netdev)
	case "aarch64":
		if res.EnableKVM {
			args = append(args, "-machine", "virt,gic-version=host", "-enable-kvm", "-cpu", "host")
		} else {
			args = append(args, "-machine", "virt,virtualization=on,gic-version=3", "-cpu", "cortex-a57")
		}
		args = append(args, "-device", "virtio-rng-pci", "-device", nicDev, "-netdev", netdev)
	case "arm":
		args = append(args,
			"-machine", "virt",
			"-cpu", "cortex-a15",
			"-device", "virtio-rng-pci",
			"-device", nicDev,
			"-netdev", netdev,
		)
	default:
		return nil, proc.UsageError("unsupported Android QEMU architecture %q", res.ArchInfo.QEMU)
	}

	if res.RootImage != "" {
		switch strings.ToLower(strings.TrimSpace(o.Storage)) {
		case "", "virtio":
			args = append(args,
				"-drive", fmt.Sprintf("file=%s,format=%s,if=none,id=hd0", res.RootImage, res.RootFormat),
				"-device", "virtio-blk-pci,drive=hd0",
			)
		case "usb":
			args = append(args,
				"-drive", fmt.Sprintf("file=%s,format=%s,if=none,id=rootdisk", res.RootImage, res.RootFormat),
				"-device", "qemu-xhci,id=xhci",
				"-device", "usb-storage,bus=xhci.0,drive=rootdisk,serial=android-root",
			)
		case "nvme":
			args = append(args,
				"-drive", fmt.Sprintf("file=%s,format=%s,if=none,id=nvme0", res.RootImage, res.RootFormat),
				"-device", "nvme,drive=nvme0,serial=android-root",
			)
		}
	}

	for idx, d := range res.ExtraDisks {
		id := fmt.Sprintf("hd%d", idx+1)
		args = append(args,
			"-drive", fmt.Sprintf("file=%s,format=%s,if=none,id=%s", d.Path, d.Format, id),
			"-device", fmt.Sprintf("virtio-blk-pci,drive=%s", id),
		)
	}

	if !o.NoSnapshot && (res.RootImage != "" || len(res.ExtraDisks) > 0) {
		args = append(args, "-snapshot")
	}
	if res.InitrdPath != "" {
		args = append(args, "-initrd", res.InitrdPath)
	}
	args = append(args,
		"-kernel", res.KernelImage,
		"-append", cmdline,
	)
	args = append(args, extraArgs...)
	return args, nil
}

func (t *Platform) runQEMU(cmd *cobra.Command, rt *platform.Runtime, o *QEMUOpts, extra []string) error {
	if o.KVM && o.NoKVM {
		return proc.UsageError("-kvm and -no-kvm cannot both be specified")
	}
	if o.Timeout < 0 {
		return proc.UsageError("-timeout must be non-negative (got %d)", o.Timeout)
	}
	if o.MemMB <= 0 {
		return proc.UsageError("-mem must be positive (got %d)", o.MemMB)
	}
	if o.SMP <= 0 {
		return proc.UsageError("-smp must be positive (got %d)", o.SMP)
	}

	archInfo, err := NormalizeArch(o.Arch)
	if err != nil {
		return err
	}

	paths := t.DefaultPaths(rt.Workspace)
	srcDir := o.SourceDir
	if srcDir == "" {
		srcDir = paths.KernelDir
	}
	distDir := ResolveDistDir(srcDir, o.DistDir, o.Profile, archInfo)

	kernelImg, err := resolveAndroidKernelImage(o.Kernel, distDir, o.Profile, archInfo)
	if err != nil {
		return err
	}

	logPath := o.LogFile
	if logPath == "" {
		logPath = filepath.Join(paths.ReproDir, "kernel.log")
	}

	switch strings.ToLower(strings.TrimSpace(o.Backend)) {
	case "", "qemu":
		return t.runQEMUBackend(cmd, rt, o, paths, archInfo, kernelImg, logPath, extra)
	case "cuttlefish", "cvd":
		return t.runCuttlefishBackend(cmd, rt, o, distDir, kernelImg, logPath, extra)
	default:
		return proc.UsageError("unsupported -backend %q (expected qemu or cuttlefish)", o.Backend)
	}
}

func (t *Platform) runQEMUBackend(
	cmd *cobra.Command,
	rt *platform.Runtime,
	o *QEMUOpts,
	paths platform.Paths,
	archInfo ArchInfo,
	kernelImg, logPath string,
	extra []string,
) error {
	initrdAbs := ""
	if o.Initrd != "" {
		if !isRegularFile(o.Initrd) {
			return proc.UsageError("initrd %q does not exist", o.Initrd)
		}
		var err error
		initrdAbs, err = realPathAbs(o.Initrd)
		if err != nil {
			return err
		}
	}

	rootImg := o.Image
	rootImgAbs := ""
	rootFmt := ""
	if rootImg == "" && initrdAbs == "" {
		rootImg = paths.ImagePath
	}
	if rootImg != "" {
		if !isRegularFile(rootImg) {
			return proc.UsageError("disk image %q does not exist (hint: create one with 'kia android create-image' or pass -image / -initrd)", rootImg)
		}
		var err error
		rootImgAbs, err = realPathAbs(rootImg)
		if err != nil {
			return err
		}
		rootFmt, err = image.DetectFormat(rootImgAbs)
		if err != nil {
			return fmt.Errorf("detect root disk format for %q: %w", rootImgAbs, err)
		}
	}

	var extraDisks []DiskSpec
	for _, d := range o.Disks {
		if !isRegularFile(d) {
			return proc.UsageError("extra disk image %q does not exist", d)
		}
		dAbs, err := realPathAbs(d)
		if err != nil {
			return err
		}
		dFmt, err := image.DetectFormat(dAbs)
		if err != nil {
			return fmt.Errorf("detect disk format for %q: %w", dAbs, err)
		}
		extraDisks = append(extraDisks, DiskSpec{Path: dAbs, Format: dFmt})
	}

	qemuBin := o.QEMUBin
	if qemuBin == "" {
		qemuBin = "qemu-system-" + archInfo.QEMU
	}
	if !rt.DryRun {
		if _, err := exec.LookPath(qemuBin); err != nil {
			return proc.UsageError("QEMU binary %q not found in PATH", qemuBin)
		}
	}

	enableKVM := qemu.KVMAvailable(archInfo.QEMU)
	if o.KVM {
		enableKVM = true
	} else if o.NoKVM {
		enableKVM = false
	}

	args, err := BuildQEMUArgs(o, ResolvedQEMU{
		ArchInfo:    archInfo,
		QEMUBin:     qemuBin,
		KernelImage: kernelImg,
		RootImage:   rootImgAbs,
		RootFormat:  rootFmt,
		ExtraDisks:  extraDisks,
		InitrdPath:  initrdAbs,
		EnableKVM:   enableKVM,
		LogPath:     logPath,
	}, extra)
	if err != nil {
		return err
	}

	err = rt.Runner.Run(cmd.Context(), proc.CmdSpec{
		Name:      qemuBin,
		Args:      args,
		LogFile:   logPath,
		AppendLog: o.AppendLog,
		Timeout:   time.Duration(o.Timeout) * time.Second,
	})
	if err != nil && o.Timeout > 0 && (proc.ExitCode(err) == proc.ExitTimeout || errors.Is(err, context.DeadlineExceeded)) {
		fmt.Fprintf(rt.Stderr, "[qemu] timeout (%ds) reached\n", o.Timeout)
	}
	return err
}

func (t *Platform) runCuttlefishBackend(
	cmd *cobra.Command,
	rt *platform.Runtime,
	o *QEMUOpts,
	distDir, kernelImg, logPath string,
	extra []string,
) error {
	if o.Instance <= 0 {
		return proc.UsageError("-instance must be a positive integer (got %d)", o.Instance)
	}
	cvdBin := o.CVDBin
	if cvdBin == "" {
		cvdBin = "launch_cvd"
	}
	if !rt.DryRun {
		if _, err := exec.LookPath(cvdBin); err != nil {
			return proc.UsageError("Cuttlefish binary %q not found in PATH", cvdBin)
		}
	}

	initrd := o.Initrd
	if initrd == "" {
		cand := filepath.Join(distDir, "initramfs.img")
		if isRegularFile(cand) {
			initrd = cand
		}
	}
	if initrd != "" {
		if !isRegularFile(initrd) {
			return proc.UsageError("Cuttlefish initramfs %q does not exist", initrd)
		}
		var err error
		initrd, err = realPathAbs(initrd)
		if err != nil {
			return err
		}
	}

	args := []string{
		"-daemon",
		"-kernel_path=" + kernelImg,
		fmt.Sprintf("--base_instance_num=%d", o.Instance),
		fmt.Sprintf("--memory_mb=%d", o.MemMB),
		fmt.Sprintf("--cpus=%d", o.SMP),
		"-report_anonymous_usage_stats=n",
	}
	if initrd != "" {
		args = append(args, "-initramfs_path="+initrd)
	}
	args = append(args, extra...)

	var env []string
	if o.CVDHome != "" {
		homeAbs, err := realPathAbs(o.CVDHome)
		if err != nil {
			return err
		}
		env = append(env, "HOME="+homeAbs)
	}

	return rt.Runner.Run(cmd.Context(), proc.CmdSpec{
		Name:      cvdBin,
		Args:      args,
		Env:       env,
		LogFile:   logPath,
		AppendLog: o.AppendLog,
		Timeout:   time.Duration(o.Timeout) * time.Second,
	})
}

func resolveAndroidKernelImage(kernelArg, distDir, profile string, arch ArchInfo) (string, error) {
	if kernelArg == "" {
		cand := filepath.Join(distDir, arch.KernelName)
		if !isRegularFile(cand) {
			return "", proc.UsageError("kernel image %q does not exist (hint: build with 'kia android build')", cand)
		}
		return realPathAbs(cand)
	}

	st, err := os.Stat(kernelArg)
	if err != nil {
		return "", proc.UsageError("kernel path %q does not exist (hint: build with 'kia android build')", kernelArg)
	}
	if !st.IsDir() {
		return realPathAbs(kernelArg)
	}

	direct := filepath.Join(kernelArg, arch.KernelName)
	if isRegularFile(direct) {
		return realPathAbs(direct)
	}
	resolvedDist := ResolveDistDir(kernelArg, "", profile, arch)
	cand := filepath.Join(resolvedDist, arch.KernelName)
	if isRegularFile(cand) {
		return realPathAbs(cand)
	}
	return "", proc.UsageError("kernel image %q not found under %q (hint: build with 'kia android build')", arch.KernelName, kernelArg)
}
