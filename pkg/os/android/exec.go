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

	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/repro"
	kiassh "github.com/Radon10043/kia/pkg/ssh"
	"github.com/Radon10043/kia/pkg/syz"
	"github.com/google/shlex"
	"github.com/spf13/cobra"
)

// ExecOpts holds all flags for `kia android exec`.
type ExecOpts struct {
	platform.CommonExecOpts

	// C / Binary options
	HostCompile bool
	CC          string
	CFlags      string
	Dynamic     bool
	Binary      bool

	// GKI module loading
	SourceDir  string
	Profile    string
	ModulesDir string
	Modules    []string

	// Syz options
	Arch         string
	Procs        int
	Repeat       int
	Sandbox      string
	Enable       string
	Disable      string
	Threaded     bool
	NoThreaded   bool
	NoHeaderOpts bool
	SkipUpload   bool
	Syzkaller    string

	// ADB options (Cuttlefish / Android device)
	ADB        string
	ADBBin     string
	ADBRoot    bool
	Permissive bool
	PullPstore string
	NDKDir     string
	APILevel   int
}

func (t *Platform) newExecCommand(rt *platform.Runtime) *cobra.Command {
	ports := t.DefaultPorts()
	o := &ExecOpts{}
	cmd := &cobra.Command{
		Use:   "exec [flags] [FILE] [-- EXTRA_ARGS...]",
		Short: "Run a C, ELF, or .syz/.prog reproducer on an Android VM (SSH) or ADB device",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			pos, extra, err := splitPositionalAndExtra(cmd, args, 1)
			if err != nil {
				return err
			}
			return t.runExec(cmd, rt, o, pos, extra)
		},
	}

	fs := cmd.Flags()
	fs.SetNormalizeFunc(platform.NormalizeAliases(map[string]string{
		"port":   "ssh-port",
		"source": "sourcedir",
		"dist":   "modules-dir",
	}))

	platform.BindCommonExecFlags(fs, &o.CommonExecOpts, platform.CommonExecOpts{
		Mode:    "auto",
		SSHPort: ports.SSH,
		Host:    "127.0.0.1",
		Timeout: 0,
	})

	// C / Binary flags
	fs.BoolVar(&o.HostCompile, "host-compile", false, "compile C reproducer on host and upload binary")
	fs.StringVar(&o.CC, "cc", "gcc", "C compiler for SSH compile (ADB mode defaults to Android NDK clang)")
	fs.StringVar(&o.CFlags, "cflags", "", "extra C compiler/linker flags (base: -O2 -pthread [-static])")
	fs.BoolVar(&o.Dynamic, "dynamic", false, "link dynamically instead of passing -static")
	fs.BoolVar(&o.Binary, "binary", false, "shortcut for -mode binary (upload pre-compiled ELF)")

	// GKI module loading flags
	fs.StringVar(&o.SourceDir, "sourcedir", "", "Android kernel repo root for resolving -module filenames (alias: -source)")
	fs.StringVar(&o.Profile, "profile", "server", "Kleaf profile used to locate dist when resolving -module names")
	fs.StringVar(&o.ModulesDir, "modules-dir", "", "directory containing GKI .ko modules (alias: -dist)")
	fs.StringArrayVar(&o.Modules, "module", nil, "GKI .ko module path or filename to upload and insmod before exec (repeatable)")

	// Syz flags
	fs.StringVar(&o.Arch, "arch", "amd64", "target architecture: amd64/x86_64, arm64/aarch64, or arm")
	fs.IntVar(&o.Procs, "procs", 8, "syz-execprog parallel processes (default: header or 8)")
	fs.IntVar(&o.Repeat, "repeat", 0, "syz-execprog repeat count, 0=infinite (default: header or 0)")
	fs.StringVar(&o.Sandbox, "sandbox", "none", "syz-execprog sandbox: none, setuid, namespace, android")
	fs.StringVar(&o.Enable, "enable", "all", "syz-execprog -enable feature list")
	fs.StringVar(&o.Disable, "disable", "", "syz-execprog -disable feature list (mutually exclusive with -enable)")
	fs.BoolVar(&o.Threaded, "threaded", false, "force threaded mode in syz-execprog")
	fs.BoolVar(&o.NoThreaded, "no-threaded", false, "disable threaded mode in syz-execprog")
	fs.BoolVar(&o.NoHeaderOpts, "no-header-opts", false, "ignore '# {...}' options comment in .syz/.prog")
	fs.BoolVar(&o.SkipUpload, "skip-upload", false, "reuse syz-execprog and syz-executor already on target")
	fs.StringVar(&o.Syzkaller, "syzkaller", "", "syzkaller checkout directory (lazily builds missing tools)")

	// ADB flags
	fs.StringVar(&o.ADB, "adb", "", "ADB device serial (e.g. 127.0.0.1:6520) to execute via adb instead of SSH")
	fs.StringVar(&o.ADBBin, "adb-bin", "adb", "adb binary path")
	fs.BoolVar(&o.ADBRoot, "adb-root", false, "run 'adb root' before pushing modules or executing")
	fs.BoolVar(&o.Permissive, "permissive", false, "run 'setenforce 0' on ADB target before executing")
	fs.StringVar(&o.PullPstore, "pull-pstore", "", "optional host path to save /sys/fs/pstore/console-ramoops* after ADB exec")
	fs.StringVar(&o.NDKDir, "ndk", "", "Android NDK root (defaults to $ANDROID_NDK_HOME or $ANDROID_NDK_ROOT)")
	fs.IntVar(&o.APILevel, "api-level", 34, "Android NDK API level for bionic cross-compilation in ADB mode")

	return cmd
}

func (t *Platform) runExec(cmd *cobra.Command, rt *platform.Runtime, o *ExecOpts, pos, extra []string) error {
	if o.Timeout < 0 {
		return proc.UsageError("-timeout must be non-negative (got %d)", o.Timeout)
	}
	if o.Threaded && o.NoThreaded {
		return proc.UsageError("-threaded and -no-threaded cannot both be specified")
	}
	if cmd.Flags().Changed("enable") && cmd.Flags().Changed("disable") {
		return proc.UsageError("-enable and -disable cannot both be specified")
	}

	reqMode, err := repro.ParseMode(o.Mode)
	if err != nil {
		return proc.UsageError("%v", err)
	}
	if o.Binary {
		reqMode = repro.ModeBinary
	}

	archInfo, err := NormalizeArch(o.Arch)
	if err != nil {
		return err
	}

	paths := t.DefaultPaths(rt.Workspace)
	filePath := o.File
	if len(pos) == 1 {
		filePath = pos[0]
	}

	cOnly := o.HostCompile || o.Dynamic || o.Binary ||
		cmd.Flags().Changed("cc") || cmd.Flags().Changed("cflags")
	syzOnly := cmd.Flags().Changed("procs") || cmd.Flags().Changed("repeat") ||
		cmd.Flags().Changed("sandbox") || cmd.Flags().Changed("enable") ||
		cmd.Flags().Changed("disable") || o.Threaded || o.NoThreaded ||
		o.NoHeaderOpts || o.SkipUpload || cmd.Flags().Changed("syzkaller")

	if filePath == "" {
		filePath = repro.ResolveDefaultFile(paths.ReproDir, reqMode, syzOnly && !cOnly)
	}
	if !isRegularFile(filePath) {
		return proc.UsageError("reproducer file %q does not exist", filePath)
	}

	mode, err := repro.DetectMode(filePath, reqMode)
	if err != nil {
		return proc.UsageError("detect execution mode for %q: %v", filePath, err)
	}

	modPaths, err := resolveModulePaths(o, paths, archInfo)
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(o.Timeout)*time.Second)
		defer cancel()
	}

	if o.ADB != "" {
		return t.execADB(ctx, cmd, rt, o, paths, archInfo, mode, filePath, modPaths, extra)
	}

	keyPath := o.Key
	if keyPath == "" {
		keyPath = paths.SSHKey
	}
	if !isRegularFile(keyPath) {
		return proc.UsageError("SSH key %q does not exist", keyPath)
	}

	switch mode {
	case repro.ModeBinary:
		return t.execSSHBinary(ctx, rt, o, filePath, keyPath, modPaths, extra)
	case repro.ModeC:
		return t.execSSHC(ctx, rt, o, filePath, keyPath, modPaths, extra)
	case repro.ModeSyz:
		return t.execSSHSyz(ctx, cmd, rt, o, paths, archInfo, filePath, keyPath, modPaths, extra)
	default:
		return proc.UsageError("unsupported execution mode %q", mode)
	}
}

func resolveModulePaths(o *ExecOpts, paths platform.Paths, arch ArchInfo) ([]string, error) {
	if len(o.Modules) == 0 {
		return nil, nil
	}
	srcDir := o.SourceDir
	if srcDir == "" {
		srcDir = paths.KernelDir
	}
	modDir := ResolveDistDir(srcDir, o.ModulesDir, o.Profile, arch)

	searchDirs := []string{modDir}
	if srcDir != "" {
		for _, rel := range []string{
			filepath.Join("bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("server_%s", arch.KleafArch)),
			filepath.Join("bazel-bin", "common-modules", "virtual-device", fmt.Sprintf("virtual_device_%s", arch.KleafArch)),
			filepath.Join("bazel-bin", "common", fmt.Sprintf("kernel_%s", arch.KleafArch)),
		} {
			cand := filepath.Join(srcDir, rel)
			if !containsPath(searchDirs, cand) {
				searchDirs = append(searchDirs, cand)
			}
		}
	}

	resolved := make([]string, 0, len(o.Modules))
	for _, raw := range o.Modules {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if isRegularFile(item) {
			abs, err := realPathAbs(item)
			if err != nil {
				return nil, err
			}
			resolved = append(resolved, abs)
			continue
		}

		names := []string{item}
		if !strings.HasSuffix(item, ".ko") {
			names = append(names, item+".ko")
		}

		found := ""
		for _, dir := range searchDirs {
			for _, name := range names {
				cand := filepath.Join(dir, name)
				if isRegularFile(cand) {
					found = cand
					break
				}
			}
			if found != "" {
				break
			}
		}
		if found == "" && isDir(modDir) {
			_ = filepath.WalkDir(modDir, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || d.IsDir() || found != "" {
					return nil
				}
				base := d.Name()
				for _, name := range names {
					if base == filepath.Base(name) {
						found = p
						return filepath.SkipAll
					}
				}
				return nil
			})
		}
		if found == "" {
			return nil, proc.UsageError("GKI module %q not found (searched %s)", item, strings.Join(searchDirs, ", "))
		}
		abs, err := realPathAbs(found)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, abs)
	}
	return resolved, nil
}

func buildInsmodPrefix(remoteDir string, modPaths []string) string {
	if len(modPaths) == 0 {
		return ""
	}
	var cmds []string
	for _, mp := range modPaths {
		name := filepath.Base(mp)
		remotePath := filepath.ToSlash(filepath.Join(remoteDir, name))
		// Ignore already-loaded modules (EEXIST) while failing on real insmod errors.
		cmds = append(cmds, fmt.Sprintf("(insmod %s 2>/tmp/kia-insmod.err || grep -qi 'File exists' /tmp/kia-insmod.err || { cat /tmp/kia-insmod.err >&2; false; })", shellQuoteArg(remotePath)))
	}
	return strings.Join(cmds, " && ") + " && "
}

func uploadModulesSSH(ctx context.Context, client *kiassh.Client, modPaths []string) error {
	for _, mp := range modPaths {
		dst := "/tmp/" + filepath.Base(mp)
		if err := client.UploadFile(ctx, mp, dst, 0o644); err != nil {
			return fmt.Errorf("upload module %q: %w", mp, err)
		}
	}
	return nil
}

func (t *Platform) execSSHBinary(ctx context.Context, rt *platform.Runtime, o *ExecOpts, filePath, keyPath string, modPaths, extra []string) error {
	remoteCmd := "cd /tmp && " + buildInsmodPrefix("/tmp", modPaths) + "chmod +x ./repro.out && ./repro.out" + formatRemoteArgs(extra)
	if rt.DryRun {
		sshCfg := kiassh.Config{Host: o.Host, Port: o.SSHPort, User: "root", KeyPath: keyPath}
		for _, mp := range modPaths {
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, mp, "/tmp/"+filepath.Base(mp), 0o644))
		}
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, filePath, "/tmp/repro.out", 0o755))
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatExecCommand(sshCfg, remoteCmd))
		return nil
	}

	client, err := dialAndroidSSH(ctx, o.Host, o.SSHPort, keyPath)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := uploadModulesSSH(ctx, client, modPaths); err != nil {
		return err
	}
	if err := client.UploadFile(ctx, filePath, "/tmp/repro.out", 0o755); err != nil {
		return err
	}
	return runRemoteSSH(ctx, client, remoteCmd, rt)
}

func (t *Platform) execSSHC(ctx context.Context, rt *platform.Runtime, o *ExecOpts, filePath, keyPath string, modPaths, extra []string) error {
	cflags, err := shlex.Split(o.CFlags)
	if err != nil {
		return proc.UsageError("parse -cflags %q: %v", o.CFlags, err)
	}
	cc := o.CC
	if cc == "" {
		cc = "gcc"
	}

	if o.HostCompile {
		if !rt.DryRun {
			if _, err := exec.LookPath(cc); err != nil {
				return proc.UsageError("host C compiler %q not found in PATH", cc)
			}
		}
		tmpPath := filepath.Join(os.TempDir(), "kia-android-repro.out")
		if !rt.DryRun {
			tmpFile, err := os.CreateTemp("", "kia-android-repro-*")
			if err != nil {
				return fmt.Errorf("create temp binary: %w", err)
			}
			tmpPath = tmpFile.Name()
			_ = tmpFile.Close()
			defer os.Remove(tmpPath)
		}

		ccArgs := []string{filePath, "-O2", "-pthread"}
		if !o.Dynamic {
			ccArgs = append(ccArgs, "-static")
		}
		ccArgs = append(ccArgs, cflags...)
		ccArgs = append(ccArgs, "-o", tmpPath)

		if err := rt.Runner.Run(ctx, proc.CmdSpec{
			Name: cc,
			Args: ccArgs,
		}); err != nil {
			return err
		}

		remoteCmd := "cd /tmp && " + buildInsmodPrefix("/tmp", modPaths) + "chmod +x ./repro.out && ./repro.out" + formatRemoteArgs(extra)
		if rt.DryRun {
			sshCfg := kiassh.Config{Host: o.Host, Port: o.SSHPort, User: "root", KeyPath: keyPath}
			for _, mp := range modPaths {
				fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, mp, "/tmp/"+filepath.Base(mp), 0o644))
			}
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, tmpPath, "/tmp/repro.out", 0o755))
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatExecCommand(sshCfg, remoteCmd))
			return nil
		}

		client, err := dialAndroidSSH(ctx, o.Host, o.SSHPort, keyPath)
		if err != nil {
			return err
		}
		defer client.Close()

		if err := uploadModulesSSH(ctx, client, modPaths); err != nil {
			return err
		}
		if err := client.UploadFile(ctx, tmpPath, "/tmp/repro.out", 0o755); err != nil {
			return err
		}
		return runRemoteSSH(ctx, client, remoteCmd, rt)
	}

	ccParts := []string{cc, "repro.c", "-O2", "-pthread"}
	if !o.Dynamic {
		ccParts = append(ccParts, "-static")
	}
	ccParts = append(ccParts, cflags...)
	ccParts = append(ccParts, "-o", "repro.out")
	remoteCmd := fmt.Sprintf("cd /tmp && %s%s && chmod +x ./repro.out && ./repro.out%s",
		buildInsmodPrefix("/tmp", modPaths), joinShellQuoted(ccParts), formatRemoteArgs(extra))

	if rt.DryRun {
		sshCfg := kiassh.Config{Host: o.Host, Port: o.SSHPort, User: "root", KeyPath: keyPath}
		for _, mp := range modPaths {
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, mp, "/tmp/"+filepath.Base(mp), 0o644))
		}
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, filePath, "/tmp/repro.c", 0o644))
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatExecCommand(sshCfg, remoteCmd))
		return nil
	}

	client, err := dialAndroidSSH(ctx, o.Host, o.SSHPort, keyPath)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := uploadModulesSSH(ctx, client, modPaths); err != nil {
		return err
	}
	if err := client.UploadFile(ctx, filePath, "/tmp/repro.c", 0o644); err != nil {
		return err
	}
	return runRemoteSSH(ctx, client, remoteCmd, rt)
}

// BuildExecprogFlags computes syz-execprog flags merging CLI > header > defaults.
func BuildExecprogFlags(
	targetOS, syzArch string,
	o *ExecOpts,
	hdr *repro.HeaderOpts,
	procsChanged, repeatChanged, sandboxChanged bool,
	extra []string,
) []string {
	if hdr == nil {
		hdr = &repro.HeaderOpts{}
	}
	if targetOS == "" {
		targetOS = "linux"
	}
	procs := o.Procs
	if !procsChanged && hdr.Procs != nil && *hdr.Procs >= 1 {
		procs = *hdr.Procs
	}

	repeat := o.Repeat
	if !repeatChanged && hdr.Repeat != nil {
		repeat = *hdr.Repeat
	}

	sandbox := o.Sandbox
	if !sandboxChanged && hdr.Sandbox != nil && *hdr.Sandbox != "" {
		sandbox = *hdr.Sandbox
	}

	flags := []string{
		"-os=" + targetOS,
		"-arch=" + syzArch,
		"-sandbox=" + sandbox,
		fmt.Sprintf("-repeat=%d", repeat),
		fmt.Sprintf("-procs=%d", procs),
	}

	if o.Disable != "" {
		flags = append(flags, "-disable="+o.Disable)
	} else {
		enable := o.Enable
		if enable == "" {
			enable = "all"
		}
		flags = append(flags, "-enable="+enable)
	}

	if o.Threaded {
		flags = append(flags, "-threaded=true")
	} else if o.NoThreaded {
		flags = append(flags, "-threaded=false")
	} else if hdr.Threaded != nil {
		flags = append(flags, fmt.Sprintf("-threaded=%t", *hdr.Threaded))
	}

	flags = append(flags, extra...)
	return flags
}

func (t *Platform) execSSHSyz(
	ctx context.Context,
	cmd *cobra.Command,
	rt *platform.Runtime,
	o *ExecOpts,
	paths platform.Paths,
	archInfo ArchInfo,
	filePath, keyPath string,
	modPaths, extra []string,
) error {
	syzDir := o.Syzkaller
	if syzDir == "" {
		syzDir = paths.SyzkallerDir
	}
	targetOS := syz.ResolveTargetOS(syzDir, "android")

	var execprogPath, executorPath string
	var err error
	if !o.SkipUpload {
		execprogPath, executorPath, err = syz.EnsureTargetBinaries(
			ctx, rt.Runner, syzDir, targetOS, archInfo.Syz, 8, t.BuildSyzTarget,
		)
		if err != nil {
			return err
		}
	}

	var hdr *repro.HeaderOpts
	if !o.NoHeaderOpts {
		hdr, err = repro.ParseHeaderFile(filePath)
		if err != nil {
			return fmt.Errorf("parse syzkaller options header in %q: %w", filePath, err)
		}
	}

	flags := BuildExecprogFlags(
		targetOS,
		archInfo.Syz,
		o,
		hdr,
		cmd.Flags().Changed("procs"),
		cmd.Flags().Changed("repeat"),
		cmd.Flags().Changed("sandbox"),
		extra,
	)

	remoteCmd := fmt.Sprintf("cd /tmp && %schmod +x ./syz-execprog ./syz-executor && ./syz-execprog %s ./repro.syz",
		buildInsmodPrefix("/tmp", modPaths), joinShellQuoted(flags))

	if rt.DryRun {
		sshCfg := kiassh.Config{Host: o.Host, Port: o.SSHPort, User: "root", KeyPath: keyPath}
		for _, mp := range modPaths {
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, mp, "/tmp/"+filepath.Base(mp), 0o644))
		}
		if !o.SkipUpload {
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, execprogPath, "/tmp/syz-execprog", 0o755))
			fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, executorPath, "/tmp/syz-executor", 0o755))
		}
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatUploadCommand(sshCfg, filePath, "/tmp/repro.syz", 0o644))
		fmt.Fprintf(rt.Stdout, "[dry-run] %s\n", kiassh.FormatExecCommand(sshCfg, remoteCmd))
		return nil
	}

	client, err := dialAndroidSSH(ctx, o.Host, o.SSHPort, keyPath)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := uploadModulesSSH(ctx, client, modPaths); err != nil {
		return err
	}
	if !o.SkipUpload {
		if err := client.UploadFile(ctx, execprogPath, "/tmp/syz-execprog", 0o755); err != nil {
			return err
		}
		if err := client.UploadFile(ctx, executorPath, "/tmp/syz-executor", 0o755); err != nil {
			return err
		}
	}
	if err := client.UploadFile(ctx, filePath, "/tmp/repro.syz", 0o644); err != nil {
		return err
	}
	return runRemoteSSH(ctx, client, remoteCmd, rt)
}

// ResolveNDKClang resolves the Android NDK bionic clang cross-compiler for archInfo.
func ResolveNDKClang(explicitCC, ndkDir string, archInfo ArchInfo, apiLevel int) string {
	if explicitCC != "" && explicitCC != "gcc" {
		return explicitCC
	}
	if apiLevel <= 0 {
		apiLevel = 34
	}
	compilerName := fmt.Sprintf("%s%d-clang", archInfo.NDKTriple, apiLevel)
	if p, err := exec.LookPath(compilerName); err == nil {
		return p
	}
	roots := []string{
		ndkDir,
		os.Getenv("ANDROID_NDK_HOME"),
		os.Getenv("ANDROID_NDK_ROOT"),
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		cand := filepath.Join(root, "toolchains", "llvm", "prebuilt", "linux-x86_64", "bin", compilerName)
		if isExecutableFile(cand) {
			return cand
		}
	}
	return compilerName
}

func (t *Platform) execADB(
	ctx context.Context,
	cmd *cobra.Command,
	rt *platform.Runtime,
	o *ExecOpts,
	paths platform.Paths,
	archInfo ArchInfo,
	mode repro.Mode,
	filePath string,
	modPaths, extra []string,
) error {
	adbBin := o.ADBBin
	if adbBin == "" {
		adbBin = "adb"
	}
	if !rt.DryRun {
		if _, err := exec.LookPath(adbBin); err != nil {
			return proc.UsageError("adb binary %q not found in PATH", adbBin)
		}
	}

	adbRun := func(args ...string) error {
		full := append([]string{"-s", o.ADB}, args...)
		return rt.Runner.Run(ctx, proc.CmdSpec{Name: adbBin, Args: full})
	}

	if o.ADBRoot {
		if err := adbRun("root"); err != nil {
			return err
		}
	}
	if o.Permissive {
		if err := adbRun("shell", "setenforce 0"); err != nil {
			return err
		}
	}

	const remoteDir = "/data/local/tmp"
	for _, mp := range modPaths {
		dst := remoteDir + "/" + filepath.Base(mp)
		if err := adbRun("push", mp, dst); err != nil {
			return err
		}
		if err := adbRun("shell", fmt.Sprintf("insmod %s || true", shellQuoteArg(dst))); err != nil {
			return err
		}
	}

	var execErr error
	switch mode {
	case repro.ModeBinary:
		if err := adbRun("push", filePath, remoteDir+"/repro.out"); err != nil {
			return err
		}
		execErr = adbRun("shell", "chmod 755 /data/local/tmp/repro.out && /data/local/tmp/repro.out"+formatRemoteArgs(extra))
	case repro.ModeC:
		cflags, err := shlex.Split(o.CFlags)
		if err != nil {
			return proc.UsageError("parse -cflags %q: %v", o.CFlags, err)
		}
		ccArg := ""
		if cmd.Flags().Changed("cc") {
			ccArg = o.CC
		}
		cc := ResolveNDKClang(ccArg, o.NDKDir, archInfo, o.APILevel)
		if !rt.DryRun {
			if _, err := exec.LookPath(cc); err != nil && !isExecutableFile(cc) {
				return proc.UsageError("Android NDK compiler %q not found (pass -ndk or -cc)", cc)
			}
		}

		tmpPath := filepath.Join(os.TempDir(), "kia-android-bionic-repro.out")
		if !rt.DryRun {
			tmpFile, err := os.CreateTemp("", "kia-android-bionic-*")
			if err != nil {
				return fmt.Errorf("create temp binary: %w", err)
			}
			tmpPath = tmpFile.Name()
			_ = tmpFile.Close()
			defer os.Remove(tmpPath)
		}

		ccArgs := []string{filePath, "-O2", "-pthread"}
		if !o.Dynamic {
			ccArgs = append(ccArgs, "-static")
		}
		ccArgs = append(ccArgs, cflags...)
		ccArgs = append(ccArgs, "-o", tmpPath)
		if err := rt.Runner.Run(ctx, proc.CmdSpec{Name: cc, Args: ccArgs}); err != nil {
			return err
		}
		if err := adbRun("push", tmpPath, remoteDir+"/repro.out"); err != nil {
			return err
		}
		execErr = adbRun("shell", "chmod 755 /data/local/tmp/repro.out && /data/local/tmp/repro.out"+formatRemoteArgs(extra))
	case repro.ModeSyz:
		syzDir := o.Syzkaller
		if syzDir == "" {
			syzDir = paths.SyzkallerDir
		}
		targetOS := syz.ResolveTargetOS(syzDir, "android")
		if !o.SkipUpload {
			execprogPath, executorPath, err := syz.EnsureTargetBinaries(
				ctx, rt.Runner, syzDir, targetOS, archInfo.Syz, 8, t.BuildSyzTarget,
			)
			if err != nil {
				return err
			}
			if err := adbRun("push", execprogPath, remoteDir+"/syz-execprog"); err != nil {
				return err
			}
			if err := adbRun("push", executorPath, remoteDir+"/syz-executor"); err != nil {
				return err
			}
		}
		if err := adbRun("push", filePath, remoteDir+"/repro.syz"); err != nil {
			return err
		}
		var hdr *repro.HeaderOpts
		var err error
		if !o.NoHeaderOpts {
			hdr, err = repro.ParseHeaderFile(filePath)
			if err != nil {
				return fmt.Errorf("parse syzkaller options header in %q: %w", filePath, err)
			}
		}
		flags := BuildExecprogFlags(
			targetOS,
			archInfo.Syz,
			o,
			hdr,
			cmd.Flags().Changed("procs"),
			cmd.Flags().Changed("repeat"),
			cmd.Flags().Changed("sandbox"),
			extra,
		)
		execErr = adbRun("shell", fmt.Sprintf("cd %s && chmod 755 ./syz-execprog ./syz-executor && ./syz-execprog %s ./repro.syz",
			remoteDir, joinShellQuoted(flags)))
	default:
		return proc.UsageError("unsupported execution mode %q", mode)
	}

	if o.PullPstore != "" {
		out, pullErr := rt.Runner.Output(ctx, proc.CmdSpec{
			Name: adbBin,
			Args: []string{"-s", o.ADB, "shell", "cat /sys/fs/pstore/console-ramoops* 2>/dev/null || true"},
		})
		if pullErr == nil && !rt.DryRun && len(out) > 0 {
			if err := os.MkdirAll(filepath.Dir(o.PullPstore), 0o755); err == nil {
				_ = os.WriteFile(o.PullPstore, syz.CleanLog(out), 0o644)
			}
		}
	}

	return execErr
}

func dialAndroidSSH(ctx context.Context, host string, port int, keyPath string) (*kiassh.Client, error) {
	return kiassh.Dial(ctx, kiassh.Config{
		Host:           host,
		Port:           port,
		User:           "root",
		KeyPath:        keyPath,
		ConnectTimeout: 10 * time.Second,
	})
}

func runRemoteSSH(ctx context.Context, client *kiassh.Client, remoteCmd string, rt *platform.Runtime) error {
	err := client.Run(ctx, remoteCmd, rt.Stdout, rt.Stderr)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return proc.TimeoutError(fmt.Errorf("remote command timed out"))
	}
	return err
}

func formatRemoteArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return " " + joinShellQuoted(args)
}

func joinShellQuoted(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuoteArg(a)
	}
	return strings.Join(quoted, " ")
}

func shellQuoteArg(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			strings.ContainsRune("._/-:=@,+", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
