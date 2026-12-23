package android

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/qemu"
	"github.com/Radon10043/kia/pkg/syz"
	"github.com/Radon10043/kia/pkg/workspace"
	"github.com/spf13/cobra"
)

func init() {
	platform.Register(&Platform{})
}

// Platform implements platform.Platform and platform.SyzTargetBuilder for Android (ACK / GKI).
type Platform struct{}

// Name returns the CLI target OS identifier.
func (t *Platform) Name() string { return "android" }

// DefaultPorts returns default forwarded host ports for Android QEMU VMs.
func (t *Platform) DefaultPorts() platform.Ports {
	return platform.Ports{
		SSH:     28241,
		QMP:     28242,
		Monitor: 28243,
	}
}

// ArchInfo holds normalized Android kernel architecture identifiers across
// Kleaf Bazel targets, QEMU system binaries, syzkaller, and Android NDK clang.
type ArchInfo struct {
	Canonical  string // x86_64, arm64, arm
	QEMU       string // x86_64, aarch64, arm
	Syz        string // amd64, arm64, arm
	KleafArch  string // x86_64, aarch64, arm
	KernelName string // bzImage, Image, zImage
	Console    string // ttyS0, ttyAMA0
	NDKTriple  string // x86_64-linux-android, aarch64-linux-android, armv7a-linux-androideabi
}

// NormalizeArch maps architecture aliases into canonical Android identifiers.
func NormalizeArch(raw string) (ArchInfo, error) {
	if strings.TrimSpace(raw) == "" {
		raw = workspace.HostArch()
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "x86_64", "amd64", "x64":
		return ArchInfo{
			Canonical:  "x86_64",
			QEMU:       "x86_64",
			Syz:        "amd64",
			KleafArch:  "x86_64",
			KernelName: "bzImage",
			Console:    "ttyS0",
			NDKTriple:  "x86_64-linux-android",
		}, nil
	case "arm64", "aarch64":
		return ArchInfo{
			Canonical:  "arm64",
			QEMU:       "aarch64",
			Syz:        "arm64",
			KleafArch:  "aarch64",
			KernelName: "Image",
			Console:    "ttyAMA0",
			NDKTriple:  "aarch64-linux-android",
		}, nil
	case "arm", "armhf", "armel", "armeabi":
		return ArchInfo{
			Canonical:  "arm",
			QEMU:       "arm",
			Syz:        "arm",
			KleafArch:  "arm",
			KernelName: "zImage",
			Console:    "ttyAMA0",
			NDKTriple:  "armv7a-linux-androideabi",
		}, nil
	default:
		return ArchInfo{}, proc.UsageError("unsupported Android architecture %q (expected x86_64/amd64, arm64/aarch64, or arm)", raw)
	}
}

// ResolveKleafTarget maps a build profile and Kleaf architecture to the
// canonical AOSP Kleaf Bazel dist target and default relative dist directory.
func ResolveKleafTarget(profile string, arch ArchInfo) (target string, relDist string, err error) {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "", "server":
		if arch.KleafArch != "x86_64" && arch.KleafArch != "aarch64" {
			return "", "", proc.UsageError("profile \"server\" supports x86_64 and arm64/aarch64 (got %q)", arch.Canonical)
		}
		return fmt.Sprintf("//common-modules/virtual-device:server_%s_dist", arch.KleafArch),
			filepath.Join("out", fmt.Sprintf("server_%s", arch.KleafArch), "dist"), nil
	case "gki", "virtual-device", "virtual_device":
		if arch.KleafArch != "x86_64" && arch.KleafArch != "aarch64" && arch.KleafArch != "arm" {
			return "", "", proc.UsageError("profile \"gki\" does not support architecture %q", arch.Canonical)
		}
		return fmt.Sprintf("//common-modules/virtual-device:virtual_device_%s_dist", arch.KleafArch),
			filepath.Join("out", fmt.Sprintf("virtual_device_%s", arch.KleafArch), "dist"), nil
	case "kernel":
		if arch.KleafArch != "x86_64" && arch.KleafArch != "aarch64" {
			return "", "", proc.UsageError("profile \"kernel\" supports x86_64 and arm64/aarch64 (got %q)", arch.Canonical)
		}
		return fmt.Sprintf("//common:kernel_%s_dist", arch.KleafArch),
			filepath.Join("out", fmt.Sprintf("kernel_%s", arch.KleafArch), "dist"), nil
	default:
		return "", "", proc.UsageError("unsupported Android build profile %q (expected server, gki, or kernel)", profile)
	}
}

// DefaultPaths resolves default Android kernel, config, Debian rootfs image,
// SSH key, repro, and syzkaller paths under ws.DataRoot().
func (t *Platform) DefaultPaths(ws workspace.Workspace) platform.Paths {
	imgPath := detectDefaultImage(ws)
	keyPath := detectDefaultSSHKey(ws, imgPath)
	return platform.Paths{
		KernelDir:    ws.KernelDir("android"),
		ConfigFile:   ws.ConfigDir("android", "android.toml"),
		ImagePath:    imgPath,
		SSHKey:       keyPath,
		ReproDir:     ws.ReproDir(),
		SyzkallerDir: ws.SyzkallerDir(),
	}
}

func detectDefaultImage(ws workspace.Workspace) string {
	dists := []string{"trixie", "bookworm", "bullseye"}
	for _, dist := range dists {
		cand := ws.ImageDir("debian", dist, dist+".img")
		if isRegularFile(cand) {
			return cand
		}
	}
	return ws.ImageDir("debian", "trixie", "trixie.img")
}

func detectDefaultSSHKey(ws workspace.Workspace, imgPath string) string {
	if imgPath != "" {
		ext := filepath.Ext(imgPath)
		sibling := strings.TrimSuffix(imgPath, ext) + ".id_rsa"
		if isRegularFile(sibling) {
			return sibling
		}
	}
	dists := []string{"trixie", "bookworm", "bullseye"}
	for _, dist := range dists {
		cand := ws.ImageDir("debian", dist, dist+".id_rsa")
		if isRegularFile(cand) {
			return cand
		}
	}
	return ws.ImageDir("debian", "trixie", "trixie.id_rsa")
}

// ResolveCommonDir locates the Linux/Android kernel git tree (`common/`)
// inside an AOSP Kleaf workspace, or returns srcDir itself when pointed
// directly at a `common/` checkout.
func ResolveCommonDir(srcDir string) string {
	if srcDir == "" {
		return ""
	}
	common := filepath.Join(srcDir, "common")
	if isRegularFile(filepath.Join(common, "Makefile")) {
		return common
	}
	if isRegularFile(filepath.Join(srcDir, "Makefile")) {
		return srcDir
	}
	return common
}

// ResolveDistDir locates the Kleaf dist artifact directory containing bzImage/Image,
// vmlinux, and GKI .ko modules.
func ResolveDistDir(srcDir, explicitDist, profile string, arch ArchInfo) string {
	if explicitDist != "" {
		if filepath.IsAbs(explicitDist) || srcDir == "" {
			return explicitDist
		}
		return filepath.Join(srcDir, explicitDist)
	}
	if srcDir == "" {
		return ""
	}

	var cands []string
	if _, relDist, err := ResolveKleafTarget(profile, arch); err == nil {
		cands = append(cands, filepath.Join(srcDir, relDist))
	}
	for _, rel := range []string{
		filepath.Join("out", fmt.Sprintf("server_%s", arch.KleafArch), "dist"),
		filepath.Join("out", fmt.Sprintf("virtual_device_%s", arch.KleafArch), "dist"),
		filepath.Join("out", fmt.Sprintf("kernel_%s", arch.KleafArch), "dist"),
		"dist",
	} {
		cand := filepath.Join(srcDir, rel)
		if !containsPath(cands, cand) {
			cands = append(cands, cand)
		}
	}

	for _, c := range cands {
		if isDir(c) && (isRegularFile(filepath.Join(c, arch.KernelName)) || isRegularFile(filepath.Join(c, "vmlinux"))) {
			return c
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return filepath.Join(srcDir, "dist")
}

// ResolveVmlinux locates the unstripped vmlinux binary under distDir,
// preferring an uncompressed DWARF copy when preferDecompressed is true.
func ResolveVmlinux(distDir string, preferDecompressed bool) string {
	if distDir == "" {
		return ""
	}
	decompressed := filepath.Join(distDir, "vmlinux.uncompressed")
	plain := filepath.Join(distDir, "vmlinux")
	if preferDecompressed && isRegularFile(decompressed) {
		return decompressed
	}
	if isRegularFile(plain) {
		return plain
	}
	if isRegularFile(decompressed) {
		return decompressed
	}
	return plain
}

// ResolveLLVMObjcopy searches the AOSP prebuilt clang toolchain and host PATH
// for llvm-objcopy used to decompress ZSTD DWARF debug sections in vmlinux.
func ResolveLLVMObjcopy(srcDir string) string {
	if srcDir != "" {
		patterns := []string{
			filepath.Join(srcDir, "prebuilts", "clang", "host", "linux-x86", "clang-*", "bin", "llvm-objcopy"),
			filepath.Join(srcDir, "prebuilts", "clang", "host", "linux-x86", "bin", "llvm-objcopy"),
		}
		for _, pat := range patterns {
			matches, err := filepath.Glob(pat)
			if err == nil && len(matches) > 0 {
				cand := matches[len(matches)-1]
				if isExecutableFile(cand) {
					return cand
				}
			}
		}
	}
	if p, err := exec.LookPath("llvm-objcopy"); err == nil {
		return p
	}
	return ""
}

// BuildSyzTarget lazily builds target-side syz-execprog and syz-executor.
// Upstream syzkaller uses TARGETOS=linux for Android kernels; forks with
// sys/android use TARGETOS=android.
func (t *Platform) BuildSyzTarget(ctx context.Context, r *proc.Runner, syzDir, syzArch string, jobs int) error {
	if jobs <= 0 {
		jobs = 8
	}
	targetOS := syz.ResolveTargetOS(syzDir, "android")
	return r.Run(ctx, proc.CmdSpec{
		Name: "make",
		Args: []string{
			"-C", syzDir,
			"TARGETOS=" + targetOS,
			"TARGETARCH=" + syzArch,
			"generate", "execprog", "executor",
			fmt.Sprintf("-j%d", jobs),
		},
	})
}

// DoctorChecks inspects host prerequisites and Android workspace readiness.
func (t *Platform) DoctorChecks(ws workspace.Workspace) []platform.DoctorCheck {
	paths := t.DefaultPaths(ws)
	hostArch, _ := NormalizeArch(workspace.HostArch())
	qemuBin := "qemu-system-" + hostArch.QEMU
	distDir := ResolveDistDir(paths.KernelDir, "", "server", hostArch)
	commonDir := ResolveCommonDir(paths.KernelDir)

	var checks []platform.DoctorCheck
	addBin := func(name, bin string, required bool, hint string) {
		if p, err := exec.LookPath(bin); err == nil {
			checks = append(checks, platform.DoctorCheck{
				Scope:  "android",
				Name:   name,
				Status: platform.DoctorOK,
				Detail: p,
			})
			return
		}
		st := platform.DoctorWarn
		if required {
			st = platform.DoctorFail
		}
		checks = append(checks, platform.DoctorCheck{
			Scope:  "android",
			Name:   name,
			Status: st,
			Detail: fmt.Sprintf("%s not found in PATH", bin),
			Hint:   hint,
		})
	}

	addBin("qemu", qemuBin, true, "install QEMU system emulation package")
	if qemu.KVMAvailable(hostArch.QEMU) {
		checks = append(checks, platform.DoctorCheck{
			Scope:  "android",
			Name:   "kvm",
			Status: platform.DoctorOK,
			Detail: "/dev/kvm readable and writable",
		})
	} else {
		checks = append(checks, platform.DoctorCheck{
			Scope:  "android",
			Name:   "kvm",
			Status: platform.DoctorWarn,
			Detail: "/dev/kvm not accessible",
			Hint:   "VMs will fall back to slower TCG emulation unless /dev/kvm is granted",
		})
	}

	addBin("git", "git", false, "install git for ACK/upstream branch verification")
	addBin("repo", "repo", false, "install AOSP repo tool to sync Android Common Kernel trees")
	addBin("adb", "adb", false, "install android-tools-adb for optional Cuttlefish/device exec")
	addBin("launch_cvd", "launch_cvd", false, "optional Cuttlefish host package for full Android userland testing")

	if objcopy := ResolveLLVMObjcopy(paths.KernelDir); objcopy != "" {
		checks = append(checks, platform.DoctorCheck{
			Scope:  "android",
			Name:   "llvm-objcopy",
			Status: platform.DoctorOK,
			Detail: objcopy,
		})
	} else {
		checks = append(checks, platform.DoctorCheck{
			Scope:  "android",
			Name:   "llvm-objcopy",
			Status: platform.DoctorWarn,
			Detail: "llvm-objcopy not found",
			Hint:   "install llvm or sync AOSP prebuilts to decompress ZSTD DWARF sections in vmlinux",
		})
	}

	checkPath := func(name, p, hint string) {
		if _, err := os.Stat(p); err == nil {
			checks = append(checks, platform.DoctorCheck{
				Scope:  "android",
				Name:   name,
				Status: platform.DoctorOK,
				Detail: p,
			})
		} else {
			checks = append(checks, platform.DoctorCheck{
				Scope:  "android",
				Name:   name,
				Status: platform.DoctorWarn,
				Detail: fmt.Sprintf("missing (%s)", p),
				Hint:   hint,
			})
		}
	}

	checkPath("config", paths.ConfigFile, "check config/android/android.toml in repository")
	checkPath("kleaf-bazel", filepath.Join(paths.KernelDir, "tools", "bazel"), "sync Android Common Kernel repo into "+paths.KernelDir)
	checkPath("common-kernel", filepath.Join(commonDir, "Makefile"), "sync Android Common Kernel common/ checkout into "+commonDir)
	checkPath("kernel-image", filepath.Join(distDir, hostArch.KernelName), "build kernel with: kia android build")
	checkPath("vmlinux", ResolveVmlinux(distDir, true), "build kernel with: kia android build")
	checkPath("rootfs-image", paths.ImagePath, "create Debian rootfs with: kia android create-image")
	checkPath("ssh-key", paths.SSHKey, "create Debian rootfs and key with: kia android create-image")
	checkPath("syzkaller", filepath.Join(paths.SyzkallerDir, "Makefile"), "clone syzkaller into "+paths.SyzkallerDir+" or pass -syzkaller")

	return checks
}

// RegisterCommands attaches all Android action subcommands under `kia android`.
func (t *Platform) RegisterCommands(rt *platform.Runtime, osCmd *cobra.Command) {
	osCmd.AddCommand(
		t.newBuildCommand(rt),
		t.newCreateImageCommand(rt),
		t.newQEMUCommand(rt),
		t.newExecCommand(rt),
		t.newSymbolizeCommand(rt),
		t.newProg2CCommand(rt),
		t.newExtractCommand(rt),
		t.newCrushCommand(rt),
	)
}

func splitPositionalAndExtra(cmd *cobra.Command, args []string, maxPositional int) (positional, extra []string, err error) {
	dash := cmd.ArgsLenAtDash()
	if dash < 0 {
		positional = args
	} else {
		positional = args[:dash]
		extra = args[dash:]
	}
	if len(positional) > maxPositional {
		return nil, nil, proc.UsageError("expected at most %d positional argument(s) before --, got %d", maxPositional, len(positional))
	}
	return positional, extra, nil
}

func isRegularFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func isExecutableFile(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && (st.Mode().Perm()&0o111 != 0)
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func containsPath(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func realPathAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	return abs, nil
}

func copyFileBytes(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// resolveProfileBazelModuleDirs returns bazel-bin directories holding
// unstripped GKI .ko modules ordered by the active Kleaf build profile.
func resolveProfileBazelModuleDirs(srcDir, profile string, arch ArchInfo) []string {
	if srcDir == "" {
		return nil
	}
	serverDir := filepath.Join(srcDir, "bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("server_%s", arch.KleafArch))
	vdevDir := filepath.Join(srcDir, "bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("virtual_device_%s", arch.KleafArch))
	kernelDir := filepath.Join(srcDir, "bazel-bin", "common", fmt.Sprintf("kernel_%s", arch.KleafArch))

	var order []string
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "gki", "virtual-device", "virtual_device":
		order = []string{vdevDir, serverDir, kernelDir}
	case "kernel":
		order = []string{kernelDir, serverDir, vdevDir}
	default:
		order = []string{serverDir, vdevDir, kernelDir}
	}

	var dirs []string
	for _, d := range order {
		if !containsPath(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// resolveProfileDotConfig returns the resolved Kleaf .config file path under
// bazel-bin for the given profile and architecture, or "" if not present.
func resolveProfileDotConfig(srcDir, profile string, arch ArchInfo) string {
	if srcDir == "" {
		return ""
	}
	serverCfg := filepath.Join(srcDir, "bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("server_%s_config", arch.KleafArch), "out_dir", ".config")
	vdevCfg := filepath.Join(srcDir, "bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("virtual_device_%s_config", arch.KleafArch), "out_dir", ".config")
	kernelCfg := filepath.Join(srcDir, "bazel-bin", "common", fmt.Sprintf("kernel_%s_config", arch.KleafArch), "out_dir", ".config")

	var order []string
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "gki", "virtual-device", "virtual_device":
		order = []string{vdevCfg, serverCfg, kernelCfg}
	case "kernel":
		order = []string{kernelCfg, serverCfg, vdevCfg}
	default:
		order = []string{serverCfg, vdevCfg, kernelCfg}
	}
	for _, cand := range order {
		if isRegularFile(cand) {
			return cand
		}
	}
	return ""
}
