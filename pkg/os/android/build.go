package android

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Radon10043/kia/pkg/platform"
	"github.com/Radon10043/kia/pkg/proc"
	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
)

// BuildOpts holds flags for `kia android build`.
type BuildOpts struct {
	SourceDir          string
	Config             string
	Profile            string
	Target             string
	Arch               string
	DistDir            string
	OutputUserRoot     string
	LTO                string
	Local              bool
	NoLocal            bool
	Stamp              bool
	NoStamp            bool
	KASAN              string
	KCSAN              bool
	Debug              bool
	NoTrim             bool
	Trim               bool
	DefconfigFragments []string
	BazelArgs          []string
	Jobs               int
	DecompressDWARF    bool
	NoDecompressDWARF  bool
	Clean              bool
}

// ParsedBuildConfig holds validated settings loaded from config/android/android.toml.
type ParsedBuildConfig struct {
	Profile            string
	Arch               string
	LTO                string
	Local              bool
	Stamp              bool
	NoTrim             bool
	KASAN              string
	KCSAN              bool
	Debug              bool
	DefconfigFragments []string
	BazelArgs          []string
	DecompressDWARF    bool
}

type rawBuildConfig struct {
	Profile            *string           `toml:"profile"`
	Arch               *string           `toml:"arch"`
	LTO                *string           `toml:"lto"`
	Local              *bool             `toml:"local"`
	Stamp              *bool             `toml:"stamp"`
	NoTrim             *bool             `toml:"notrim"`
	KASAN              *string           `toml:"kasan"`
	KCSAN              *bool             `toml:"kcsan"`
	Debug              *bool             `toml:"debug"`
	DefconfigFragments []string          `toml:"defconfig_fragments"`
	BazelArgs          []string          `toml:"bazel_args"`
	Artifacts          *rawArtifactsConf `toml:"artifacts"`
}

type rawArtifactsConf struct {
	DecompressDWARF *bool `toml:"decompress_dwarf"`
}

func (t *Platform) newBuildCommand(rt *platform.Runtime) *cobra.Command {
	o := &BuildOpts{}
	cmd := &cobra.Command{
		Use:   "build [flags] [-- EXTRA_BAZEL_ARGS...]",
		Short: "Build an Android Common Kernel (ACK / GKI) tree via Kleaf Bazel",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, extra, err := splitPositionalAndExtra(cmd, args, 0)
			if err != nil {
				return err
			}
			return t.runBuild(cmd, rt, o, extra)
		},
	}

	fs := cmd.Flags()
	fs.SetNormalizeFunc(platform.NormalizeAliases(map[string]string{
		"source": "sourcedir",
		"outdir": "dist",
	}))
	fs.StringVar(&o.SourceDir, "sourcedir", "", "Android kernel repo root containing tools/bazel and common/ (alias: -source)")
	fs.StringVar(&o.Config, "config", "", "Android Kleaf TOML config (default: config/android/android.toml)")
	fs.StringVar(&o.Profile, "profile", "", "Kleaf build profile: server (default), gki, or kernel")
	fs.StringVar(&o.Target, "target", "", "override Kleaf Bazel dist target directly (e.g. //common:kernel_x86_64_dist)")
	fs.StringVar(&o.Arch, "arch", "", "target architecture: x86_64/amd64, arm64/aarch64, or arm")
	fs.StringVar(&o.DistDir, "dist", "", "override output dist directory (alias: -outdir)")
	fs.StringVar(&o.OutputUserRoot, "output-user-root", "", "Bazel --output_user_root startup directory (auto-reuses <sourcedir>/.bazel_cache if present)")
	fs.StringVar(&o.LTO, "lto", "", "override Kleaf --lto mode: none, default, thin, or full")
	fs.BoolVar(&o.Local, "local", false, "pass --config=local to Kleaf for faster incremental local builds")
	fs.BoolVar(&o.NoLocal, "no-local", false, "disable --config=local (force fully sandboxed Kleaf build)")
	fs.BoolVar(&o.Stamp, "stamp", false, "pass --config=stamp to Kleaf to embed clean git SCM version (removes -maybe-dirty)")
	fs.BoolVar(&o.NoStamp, "no-stamp", false, "disable --config=stamp even when enabled in TOML")
	fs.StringVar(&o.KASAN, "kasan", "", "enable Kleaf KASAN mode: generic (default), sw_tags, default, or none/off to disable")
	fs.BoolVar(&o.KCSAN, "kcsan", false, "enable Kleaf --kcsan concurrency sanitizer")
	fs.BoolVar(&o.Debug, "debug", false, "enable Kleaf --debug build mode")
	fs.BoolVar(&o.NoTrim, "notrim", false, "pass --notrim to Kleaf (disables KMI symbol trimming)")
	fs.BoolVar(&o.Trim, "trim", false, "disable --notrim even when enabled in TOML")
	fs.StringArrayVar(&o.DefconfigFragments, "defconfig-fragment", nil, "extra Kleaf --defconfig_fragment label (repeatable, external to common/)")
	fs.StringArrayVar(&o.BazelArgs, "bazel-arg", nil, "extra Kleaf Bazel build flag (repeatable)")
	fs.IntVar(&o.Jobs, "jobs", 0, "parallel jobs passed to Bazel --jobs=<N> and Kleaf --make_jobs=<N> (0 uses Kleaf default)")
	fs.BoolVar(&o.DecompressDWARF, "decompress-dwarf", false, "decompress ZSTD DWARF sections into vmlinux.uncompressed via llvm-objcopy")
	fs.BoolVar(&o.NoDecompressDWARF, "no-decompress-dwarf", false, "skip decompressing DWARF sections after build")
	fs.BoolVar(&o.Clean, "clean", false, "run 'tools/bazel clean' before building")
	return cmd
}

// ParseBuildConfig strictly parses and validates an Android Kleaf TOML config.
func ParseBuildConfig(cfgPath string) (*ParsedBuildConfig, error) {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", cfgPath, err)
	}

	var parsed rawBuildConfig
	dec := toml.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%s: invalid Android TOML config: %w", cfgPath, err)
	}

	cfg := &ParsedBuildConfig{
		Profile:         "server",
		Arch:            "x86_64",
		LTO:             "none",
		Local:           true,
		Stamp:           true,
		NoTrim:          true,
		KASAN:           "generic",
		DecompressDWARF: true,
	}
	if parsed.Profile != nil && strings.TrimSpace(*parsed.Profile) != "" {
		cfg.Profile = strings.ToLower(strings.TrimSpace(*parsed.Profile))
	}
	if parsed.Arch != nil && strings.TrimSpace(*parsed.Arch) != "" {
		cfg.Arch = strings.TrimSpace(*parsed.Arch)
	}
	if parsed.LTO != nil {
		cfg.LTO = strings.ToLower(strings.TrimSpace(*parsed.LTO))
	}
	if parsed.Local != nil {
		cfg.Local = *parsed.Local
	}
	if parsed.Stamp != nil {
		cfg.Stamp = *parsed.Stamp
	}
	if parsed.NoTrim != nil {
		cfg.NoTrim = *parsed.NoTrim
	}
	if parsed.KASAN != nil {
		cfg.KASAN = normalizeKASAN(*parsed.KASAN)
	}
	if parsed.KCSAN != nil {
		cfg.KCSAN = *parsed.KCSAN
	}
	if parsed.Debug != nil {
		cfg.Debug = *parsed.Debug
	}
	cfg.DefconfigFragments = append(cfg.DefconfigFragments, parsed.DefconfigFragments...)
	cfg.BazelArgs = append(cfg.BazelArgs, parsed.BazelArgs...)
	if parsed.Artifacts != nil && parsed.Artifacts.DecompressDWARF != nil {
		cfg.DecompressDWARF = *parsed.Artifacts.DecompressDWARF
	}

	archInfo, err := NormalizeArch(cfg.Arch)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", cfgPath, err)
	}
	if _, _, err := ResolveKleafTarget(cfg.Profile, archInfo); err != nil {
		return nil, fmt.Errorf("%s: %w", cfgPath, err)
	}
	if err := validateLTO(cfg.LTO); err != nil {
		return nil, fmt.Errorf("%s: %w", cfgPath, err)
	}
	if err := validateKASAN(cfg.KASAN); err != nil {
		return nil, fmt.Errorf("%s: %w", cfgPath, err)
	}
	return cfg, nil
}

func validateLTO(lto string) error {
	switch lto {
	case "", "none", "default", "thin", "full":
		return nil
	default:
		return proc.UsageError("unsupported -lto value %q (expected none, default, thin, or full)", lto)
	}
}

func normalizeKASAN(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "none" || v == "off" {
		return ""
	}
	return v
}

func validateKASAN(kasan string) error {
	switch normalizeKASAN(kasan) {
	case "", "generic", "sw_tags", "default":
		return nil
	default:
		return proc.UsageError("unsupported -kasan value %q (expected generic, sw_tags, default, or none)", kasan)
	}
}

// BuildKleafArgs constructs the exact `tools/bazel [startup] run ...` argument
// slice for a Kleaf dist build.
func BuildKleafArgs(target, distAbs, outputUserRoot string, cfg *ParsedBuildConfig, jobs int, extra []string) []string {
	var args []string
	if outputUserRoot != "" {
		args = append(args, "--output_user_root="+outputUserRoot)
	}
	args = append(args, "run")
	if cfg.Local {
		args = append(args, "--config=local")
	}
	if cfg.Stamp {
		args = append(args, "--config=stamp")
	}
	if cfg.LTO != "" {
		args = append(args, "--lto="+cfg.LTO)
	}
	if cfg.NoTrim {
		args = append(args, "--notrim")
	}
	switch cfg.KASAN {
	case "generic":
		args = append(args, "--kasan_generic")
	case "sw_tags":
		args = append(args, "--kasan_sw_tags")
	case "default":
		args = append(args, "--kasan")
	}
	if cfg.KCSAN {
		args = append(args, "--kcsan")
	}
	if cfg.Debug {
		args = append(args, "--debug")
	}
	for _, frag := range cfg.DefconfigFragments {
		frag = strings.TrimSpace(frag)
		if frag != "" {
			args = append(args, "--defconfig_fragment="+frag)
		}
	}
	if jobs > 0 {
		args = append(args, fmt.Sprintf("--jobs=%d", jobs), fmt.Sprintf("--make_jobs=%d", jobs))
	}
	args = append(args, cfg.BazelArgs...)
	args = append(args, extra...)
	args = append(args, target)
	if distAbs != "" {
		args = append(args, "--", "--destdir="+distAbs)
	}
	return args
}

func (t *Platform) runBuild(cmd *cobra.Command, rt *platform.Runtime, o *BuildOpts, extra []string) error {
	if o.NoTrim && o.Trim {
		return proc.UsageError("-notrim and -trim cannot both be specified")
	}
	if o.Local && o.NoLocal {
		return proc.UsageError("-local and -no-local cannot both be specified")
	}
	if o.Stamp && o.NoStamp {
		return proc.UsageError("-stamp and -no-stamp cannot both be specified")
	}
	if o.DecompressDWARF && o.NoDecompressDWARF {
		return proc.UsageError("-decompress-dwarf and -no-decompress-dwarf cannot both be specified")
	}
	if o.Jobs < 0 {
		return proc.UsageError("-jobs must be non-negative (got %d)", o.Jobs)
	}

	paths := t.DefaultPaths(rt.Workspace)
	cfgPath := o.Config
	if cfgPath == "" {
		cfgPath = paths.ConfigFile
	}

	cfg := &ParsedBuildConfig{
		Profile:         "server",
		Arch:            "x86_64",
		LTO:             "none",
		Local:           true,
		Stamp:           true,
		NoTrim:          true,
		KASAN:           "generic",
		DecompressDWARF: true,
	}
	if cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			parsed, err := ParseBuildConfig(cfgPath)
			if err != nil {
				return proc.UsageError("%v", err)
			}
			cfg = parsed
		} else if cmd.Flags().Changed("config") {
			return proc.UsageError("Android TOML config %q does not exist", cfgPath)
		}
	}

	if o.Profile != "" {
		cfg.Profile = strings.ToLower(strings.TrimSpace(o.Profile))
	}
	if o.Arch != "" {
		cfg.Arch = strings.TrimSpace(o.Arch)
	}
	if cmd.Flags().Changed("lto") {
		cfg.LTO = strings.ToLower(strings.TrimSpace(o.LTO))
	}
	if o.Local {
		cfg.Local = true
	} else if o.NoLocal {
		cfg.Local = false
	}
	if o.Stamp {
		cfg.Stamp = true
	} else if o.NoStamp {
		cfg.Stamp = false
	}
	if o.NoTrim {
		cfg.NoTrim = true
	} else if o.Trim {
		cfg.NoTrim = false
	}
	if cmd.Flags().Changed("kasan") {
		cfg.KASAN = normalizeKASAN(o.KASAN)
	}
	if o.KCSAN {
		cfg.KCSAN = true
	}
	if o.Debug {
		cfg.Debug = true
	}
	if len(o.DefconfigFragments) > 0 {
		cfg.DefconfigFragments = append(cfg.DefconfigFragments, o.DefconfigFragments...)
	}
	if len(o.BazelArgs) > 0 {
		cfg.BazelArgs = append(cfg.BazelArgs, o.BazelArgs...)
	}
	if o.DecompressDWARF {
		cfg.DecompressDWARF = true
	} else if o.NoDecompressDWARF {
		cfg.DecompressDWARF = false
	}

	archInfo, err := NormalizeArch(cfg.Arch)
	if err != nil {
		return err
	}
	if err := validateLTO(cfg.LTO); err != nil {
		return err
	}
	if err := validateKASAN(cfg.KASAN); err != nil {
		return err
	}
	if cfg.KASAN == "sw_tags" && archInfo.Canonical != "arm64" {
		return proc.UsageError("-kasan sw_tags is only supported on arm64/aarch64 (got %q)", archInfo.Canonical)
	}

	target, relDist, err := ResolveKleafTarget(cfg.Profile, archInfo)
	if err != nil && o.Target == "" {
		return err
	}
	if o.Target != "" {
		target = strings.TrimSpace(o.Target)
		if relDist == "" {
			relDist = "dist"
		}
	}

	srcDir := o.SourceDir
	if srcDir == "" {
		srcDir = paths.KernelDir
	}
	srcAbs, err := realPathAbs(srcDir)
	if err != nil {
		return fmt.Errorf("resolve source dir %q: %w", srcDir, err)
	}
	bazelBin := filepath.Join(srcAbs, "tools", "bazel")
	if !isRegularFile(bazelBin) {
		return proc.UsageError("Kleaf Bazel launcher %q not found (pass -sourcedir pointing at the AOSP kernel repo root)", bazelBin)
	}

	distAbs := filepath.Join(srcAbs, relDist)
	if o.DistDir != "" {
		if filepath.IsAbs(o.DistDir) {
			distAbs = o.DistDir
		} else {
			distAbs = filepath.Join(srcAbs, o.DistDir)
		}
	}

	outputUserRoot := o.OutputUserRoot
	if outputUserRoot == "" {
		cand := filepath.Join(srcAbs, ".bazel_cache")
		if isDir(cand) {
			outputUserRoot = cand
		}
	}
	if outputUserRoot != "" {
		outputUserRoot, err = filepath.Abs(outputUserRoot)
		if err != nil {
			return fmt.Errorf("resolve -output-user-root %q: %w", outputUserRoot, err)
		}
	}

	// Warn early if common/ has uncommitted Kleaf build/module-list edits
	// (e.g. removed entries in bazel/modules_private.bzl) which can break
	// module_outs validation on clean profiles.
	if !rt.DryRun {
		commonDir := ResolveCommonDir(srcAbs)
		if isDir(commonDir) {
			if out, gitErr := exec.Command("git", "-C", commonDir, "status", "--porcelain", "--", "BUILD.bazel", "bazel/").Output(); gitErr == nil {
				if dirty := strings.TrimSpace(string(out)); dirty != "" {
					fmt.Fprintf(rt.Stderr, "[build] warning: %s has uncommitted Kleaf build/module-list changes:\n%s\n", commonDir, dirty)
					fmt.Fprintf(rt.Stderr, "[build] hint: clean upstream profiles (server/gki) expect unmodified common/bazel/modules_private.bzl\n")
				}
			}
		}
	}

	ctx := cmd.Context()
	if o.Clean {
		var cleanArgs []string
		if outputUserRoot != "" {
			cleanArgs = append(cleanArgs, "--output_user_root="+outputUserRoot)
		}
		cleanArgs = append(cleanArgs, "clean")
		if err := rt.Runner.Run(ctx, proc.CmdSpec{
			Name: bazelBin,
			Args: cleanArgs,
			Dir:  srcAbs,
		}); err != nil {
			return err
		}
	}

	kleafArgs := BuildKleafArgs(target, distAbs, outputUserRoot, cfg, o.Jobs, extra)
	if err := rt.Runner.Run(ctx, proc.CmdSpec{
		Name: bazelBin,
		Args: kleafArgs,
		Dir:  srcAbs,
	}); err != nil {
		return err
	}

	vmlinuxPath := filepath.Join(distAbs, "vmlinux")
	kimgPath := filepath.Join(distAbs, archInfo.KernelName)

	if cfg.DecompressDWARF {
		objcopy := ResolveLLVMObjcopy(srcAbs)
		uncompPath := filepath.Join(distAbs, "vmlinux.uncompressed")
		if objcopy != "" {
			if err := rt.Runner.Run(ctx, proc.CmdSpec{
				Name: objcopy,
				Args: []string{"--decompress-debug-sections", vmlinuxPath, uncompPath},
			}); err != nil {
				return fmt.Errorf("decompress DWARF sections in %q: %w", vmlinuxPath, err)
			}
		} else if !rt.DryRun {
			fmt.Fprintf(rt.Stderr, "[build] warning: llvm-objcopy not found; skipping DWARF decompression\n")
		}
	}

	if rt.DryRun {
		return nil
	}

	if !isRegularFile(vmlinuxPath) {
		return fmt.Errorf("build completed but expected vmlinux %q is missing", vmlinuxPath)
	}
	if !isRegularFile(kimgPath) {
		return fmt.Errorf("build completed but expected kernel image %q is missing", kimgPath)
	}

	modDir, modCount, err := stageDistModules(srcAbs, distAbs, cfg.Profile, archInfo)
	if err != nil {
		fmt.Fprintf(rt.Stderr, "[build] warning: failed to archive .ko modules into %s: %v\n", filepath.Join(distAbs, "modules"), err)
	}
	dotCfgDst, dotCfgErr := stageDistDotConfig(srcAbs, distAbs, cfg.Profile, archInfo)
	if dotCfgErr != nil {
		fmt.Fprintf(rt.Stderr, "[build] warning: failed to copy resolved .config into %s: %v\n", distAbs, dotCfgErr)
	}

	fmt.Fprintf(rt.Stdout, "[build] dist:    %s\n", distAbs)
	fmt.Fprintf(rt.Stdout, "[build] vmlinux: %s\n", vmlinuxPath)
	fmt.Fprintf(rt.Stdout, "[build] image:   %s\n", kimgPath)
	if modCount > 0 {
		fmt.Fprintf(rt.Stdout, "[build] modules: %s (%d .ko)\n", modDir, modCount)
	}
	if dotCfgDst != "" {
		fmt.Fprintf(rt.Stdout, "[build] config:  %s\n", dotCfgDst)
	}
	return nil
}

// stageDistModules copies matching unstripped .ko modules from the active
// profile's bazel-bin directory into <distAbs>/modules/ so each dist directory
// stays self-contained across builds with different configs/sanitizers.
func stageDistModules(srcAbs, distAbs, profile string, arch ArchInfo) (string, int, error) {
	var srcModDir string
	for _, cand := range resolveProfileBazelModuleDirs(srcAbs, profile, arch) {
		entries, err := os.ReadDir(cand)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".ko") {
				srcModDir = cand
				break
			}
		}
		if srcModDir != "" {
			break
		}
	}
	if srcModDir == "" {
		return "", 0, nil
	}

	dstModDir := filepath.Join(distAbs, "modules")
	if err := os.MkdirAll(dstModDir, 0o755); err != nil {
		return "", 0, err
	}
	// Remove stale .ko files from prior builds targeting the same dist dir.
	if existing, err := os.ReadDir(dstModDir); err == nil {
		for _, e := range existing {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".ko") {
				_ = os.Remove(filepath.Join(dstModDir, e.Name()))
			}
		}
	}

	entries, err := os.ReadDir(srcModDir)
	if err != nil {
		return "", 0, err
	}
	copied := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ko") {
			continue
		}
		src := filepath.Join(srcModDir, e.Name())
		if !isRegularFile(src) {
			continue
		}
		dst := filepath.Join(dstModDir, e.Name())
		if err := copyFileBytes(src, dst); err != nil {
			return "", copied, err
		}
		copied++
	}
	return dstModDir, copied, nil
}

// stageDistDotConfig copies the resolved Kleaf .config for the active profile
// into <distAbs>/kernel_<arch>_dot_config when available.
func stageDistDotConfig(srcAbs, distAbs, profile string, arch ArchInfo) (string, error) {
	src := resolveProfileDotConfig(srcAbs, profile, arch)
	if src == "" {
		return "", nil
	}
	dst := filepath.Join(distAbs, fmt.Sprintf("kernel_%s_dot_config", arch.KleafArch))
	if err := copyFileBytes(src, dst); err != nil {
		return "", err
	}
	return dst, nil
}
