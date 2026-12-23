package android

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/Radon10043/kia/pkg/syz"
	"github.com/spf13/cobra"
)

var kleafSandboxPathRe = regexp.MustCompile(`(?:/?proc/self/cwd/common/|/?proc/self/cwd/)`)

// NormalizeKleafPaths strips Bazel/Kleaf sandbox prefixes such as
// `proc/self/cwd/common/` from Android GKI stack traces and symbolized output
// so source file paths match upstream kernel tree layout.
func NormalizeKleafPaths(data []byte) []byte {
	return kleafSandboxPathRe.ReplaceAll(data, nil)
}

// SymbolizeOpts holds all flags for `kia android symbolize`.
type SymbolizeOpts struct {
	platform.CommonSymbolizeOpts
	Profile          string
	DistDir          string
	DecodeStacktrace bool
	KeepKleafPaths   bool
}

func (t *Platform) newSymbolizeCommand(rt *platform.Runtime) *cobra.Command {
	o := &SymbolizeOpts{}
	cmd := &cobra.Command{
		Use:   "symbolize [flags]",
		Short: "Clean, normalize Kleaf paths, and symbolize an Android kernel crash log",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return t.runSymbolize(cmd, rt, o)
		},
	}

	fs := cmd.Flags()
	fs.SetNormalizeFunc(platform.NormalizeAliases(map[string]string{
		"kernel-obj": "objdir",
		"source":     "sourcedir",
	}))
	platform.BindCommonSymbolizeFlags(fs, &o.CommonSymbolizeOpts, platform.CommonSymbolizeOpts{
		Arch: "amd64",
	})
	fs.StringVar(&o.Profile, "profile", "server", "Kleaf profile used to locate dist when -objdir/-dist is omitted")
	fs.StringVar(&o.DistDir, "dist", "", "Kleaf dist directory containing vmlinux (alternative to -objdir)")
	fs.BoolVar(&o.DecodeStacktrace, "decode-stacktrace", false, "use common/scripts/decode_stacktrace.sh instead of syz-symbolize")
	fs.BoolVar(&o.KeepKleafPaths, "keep-kleaf-paths", false, "keep raw proc/self/cwd/common/ Kleaf sandbox prefixes in output")
	return cmd
}

func (t *Platform) runSymbolize(cmd *cobra.Command, rt *platform.Runtime, o *SymbolizeOpts) error {
	archInfo, err := NormalizeArch(o.Arch)
	if err != nil {
		return err
	}

	paths := t.DefaultPaths(rt.Workspace)
	logPath := o.Log
	if logPath == "" {
		logPath = filepath.Join(paths.ReproDir, "kernel.log")
	}
	if !isRegularFile(logPath) {
		return proc.UsageError("kernel log %q does not exist", logPath)
	}

	srcDir := o.SourceDir
	if srcDir == "" {
		srcDir = paths.KernelDir
	}
	if !isDir(srcDir) {
		return proc.UsageError("Android kernel source directory %q does not exist", srcDir)
	}
	srcAbs, err := realPathAbs(srcDir)
	if err != nil {
		return err
	}
	commonAbs := ResolveCommonDir(srcAbs)
	if !isDir(commonAbs) {
		return proc.UsageError("Android common/ kernel directory %q does not exist", commonAbs)
	}

	outDir := o.OutDir
	if outDir == "" {
		outDir = filepath.Join(paths.ReproDir, "symbolize")
	}
	outLog := o.OutLog
	if outLog == "" {
		outLog = filepath.Join(paths.ReproDir, "symbolize.log")
	}

	useOutDir := true
	explicitOutDir := cmd.Flags().Changed("outdir")
	if o.Output != "" {
		outLog = o.Output
		if !explicitOutDir {
			useOutDir = false
		}
	}

	tmpDir, err := os.MkdirTemp("", "kia-android-symbolize-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	objArg := o.ObjDir
	if objArg == "" && o.DistDir != "" {
		objArg = o.DistDir
	}
	objAbs, vmlinuxPath, err := resolveAndroidObjDir(objArg, srcAbs, o.Profile, archInfo, tmpDir, rt.DryRun)
	if err != nil {
		return err
	}
	if !isRegularFile(vmlinuxPath) {
		return proc.UsageError("%q not found (hint: build kernel with 'kia android build' or pass -objdir)", vmlinuxPath)
	}

	rawLog, err := os.ReadFile(logPath)
	if err != nil {
		return fmt.Errorf("read kernel log %q: %w", logPath, err)
	}
	cleaned := syz.CleanLog(rawLog)
	if !o.KeepKleafPaths {
		cleaned = NormalizeKleafPaths(cleaned)
	}
	cleanLogPath := filepath.Join(tmpDir, "kernel.clean.log")
	if err := os.WriteFile(cleanLogPath, cleaned, 0o644); err != nil {
		return fmt.Errorf("write cleaned log: %w", err)
	}

	ctx := cmd.Context()
	var rawOut []byte

	if o.DecodeStacktrace {
		decodeSH := filepath.Join(commonAbs, "scripts", "decode_stacktrace.sh")
		if !isRegularFile(decodeSH) {
			return proc.UsageError("%q not found in Android common/ kernel tree", decodeSH)
		}
		rawOut, err = rt.Runner.Output(ctx, proc.CmdSpec{
			Name:  "bash",
			Args:  []string{decodeSH, vmlinuxPath, commonAbs},
			Stdin: bytes.NewReader(cleaned),
		})
		if err != nil {
			return err
		}
	} else {
		syzDir := o.Syzkaller
		if syzDir == "" {
			syzDir = paths.SyzkallerDir
		}
		symbBin, err := syz.EnsureHostTool(ctx, rt.Runner, syzDir, syz.ToolSymbolize, 8)
		if err != nil {
			return err
		}
		targetOS := syz.ResolveTargetOS(syzDir, "android")
		symbArgs := []string{
			"-os=" + targetOS,
			"-arch=" + archInfo.Syz,
			"-kernel_src=" + commonAbs,
			"-kernel_obj=" + objAbs,
		}
		if useOutDir && outDir != "" {
			if !rt.DryRun {
				if err := os.MkdirAll(outDir, 0o755); err != nil {
					return fmt.Errorf("create outdir %q: %w", outDir, err)
				}
			}
			symbArgs = append(symbArgs, "-outdir="+outDir)
		}
		symbArgs = append(symbArgs, cleanLogPath)
		rawOut, err = rt.Runner.Output(ctx, proc.CmdSpec{
			Name: symbBin,
			Args: symbArgs,
			Env:  syz.SymbolizeEnv(),
		})
		if err != nil {
			return err
		}
	}

	if rt.DryRun {
		return nil
	}

	finalBytes := syz.StripCR(rawOut)
	if !o.KeepKleafPaths {
		finalBytes = NormalizeKleafPaths(finalBytes)
	}
	if outLog == "-" {
		_, err = rt.Stdout.Write(finalBytes)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outLog), 0o755); err != nil {
		return fmt.Errorf("create parent dir for %q: %w", outLog, err)
	}
	return os.WriteFile(outLog, finalBytes, 0o644)
}

func resolveAndroidObjDir(objArg, srcAbs, profile string, arch ArchInfo, tmpDir string, dryRun bool) (objDir, vmlinuxPath string, err error) {
	var baseDir, vmFile string
	if objArg == "" {
		baseDir = ResolveDistDir(srcAbs, "", profile, arch)
		vmFile = ResolveVmlinux(baseDir, true)
	} else {
		st, err := os.Stat(objArg)
		if err != nil {
			return "", "", proc.UsageError("kernel obj path %q does not exist", objArg)
		}
		if st.IsDir() {
			baseDir, err = realPathAbs(objArg)
			if err != nil {
				return "", "", err
			}
			vmFile = ResolveVmlinux(baseDir, true)
		} else {
			vmFile, err = realPathAbs(objArg)
			if err != nil {
				return "", "", err
			}
			baseDir = filepath.Dir(vmFile)
		}
	}

	if dryRun || !isRegularFile(vmFile) {
		return baseDir, vmFile, nil
	}

	koPaths := collectAndroidModuleObjects(baseDir, srcAbs, profile, arch)
	if filepath.Base(vmFile) == "vmlinux" && len(koPaths) == 0 {
		return baseDir, vmFile, nil
	}

	linkDir := filepath.Join(tmpDir, "obj")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		return "", "", err
	}
	linkPath := filepath.Join(linkDir, "vmlinux")
	if err := os.Symlink(vmFile, linkPath); err != nil {
		return "", "", err
	}
	for _, ko := range koPaths {
		dst := filepath.Join(linkDir, filepath.Base(ko))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := os.Symlink(ko, dst); err != nil {
			return "", "", err
		}
	}
	return linkDir, linkPath, nil
}

// collectAndroidModuleObjects locates unstripped GKI .ko module binaries so
// syz-symbolize resolves file:line annotations for loadable module frames
// (e.g. [incrementalfs]) alongside vmlinux.
func collectAndroidModuleObjects(baseDir, srcAbs, profile string, arch ArchInfo) []string {
	var dirs []string
	addDir := func(d string) {
		if d != "" && isDir(d) && !containsPath(dirs, d) {
			dirs = append(dirs, d)
		}
	}

	// Explicit/dist objdir modules (including archived <dist>/modules/) take
	// highest precedence over shared bazel-bin outputs.
	if baseDir != "" {
		addDir(filepath.Join(baseDir, "modules"))
		addDir(baseDir)
	}

	if srcAbs != "" {
		distDir := ResolveDistDir(srcAbs, "", profile, arch)
		if distDir != "" {
			addDir(filepath.Join(distDir, "modules"))
			addDir(distDir)
		}
		for _, cand := range resolveProfileBazelModuleDirs(srcAbs, profile, arch) {
			addDir(cand)
		}
	}

	seen := make(map[string]struct{})
	var mods []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ko") {
				continue
			}
			if _, dup := seen[e.Name()]; dup {
				continue
			}
			cand := filepath.Join(dir, e.Name())
			if !isRegularFile(cand) {
				continue
			}
			abs, err := realPathAbs(cand)
			if err != nil {
				continue
			}
			seen[e.Name()] = struct{}{}
			mods = append(mods, abs)
		}
	}
	return mods
}
