package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type goListPkg struct {
	ImportPath string
	Dir        string
}

type serviceDef struct {
	ServiceName string
	EnvKey      string
	ImportPath  string
}

var serviceNameConstRe = regexp.MustCompile(`(?m)^\s*([A-Za-z0-9_]*ServiceName)\s*=\s*"([^"]+)"`)

var gatewayExcludedServices = map[string]bool{
	"localization.v1.LocalizationService": true,
}

func main() {
	moduleDir, err := os.Getwd()
	if err != nil {
		fatalf("getwd: %v", err)
	}

	pkgs, err := listConnectPackages(moduleDir)
	if err != nil {
		fatalf("list connect packages: %v", err)
	}

	services, err := discoverServices(pkgs)
	if err != nil {
		fatalf("discover services: %v", err)
	}
	if len(services) == 0 {
		fatalf("no public service names discovered from vihi-gen-go connect packages")
	}

	target := filepath.Join(moduleDir, "internal", "gateway", "static_registry_gen.go")
	if err := writeGeneratedFile(target, services); err != nil {
		fatalf("write generated file: %v", err)
	}
	fmt.Printf("generated %s (%d services)\n", target, len(services))
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func listConnectPackages(moduleDir string) ([]goListPkg, error) {
	cmd := exec.Command("go", "list", "-json", "git.xsenth.com/neosenth/vihi-gen-go/...")
	cmd.Dir = moduleDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		errOutput := strings.TrimSpace(stderr.String())
		stdout := strings.TrimSpace(string(out))
		if errOutput != "" && stdout != "" {
			return nil, fmt.Errorf("go list failed: %w; stderr: %s; stdout: %s", err, errOutput, stdout)
		}
		if errOutput != "" {
			return nil, fmt.Errorf("go list failed: %w; stderr: %s", err, errOutput)
		}
		if stdout != "" {
			return nil, fmt.Errorf("go list failed: %w; stdout: %s", err, stdout)
		}
		return nil, fmt.Errorf("go list failed: %w", err)
	}

	dec := json.NewDecoder(bytes.NewReader(out))
	var outPkgs []goListPkg
	for dec.More() {
		var pkg goListPkg
		if err := dec.Decode(&pkg); err != nil {
			return nil, fmt.Errorf("decode go list json: %w", err)
		}
		if strings.HasSuffix(pkg.ImportPath, "connect") {
			outPkgs = append(outPkgs, pkg)
		}
	}
	sort.Slice(outPkgs, func(i, j int) bool { return outPkgs[i].ImportPath < outPkgs[j].ImportPath })
	return outPkgs, nil
}

func discoverServices(pkgs []goListPkg) ([]serviceDef, error) {
	seenService := make(map[string]bool)
	var services []serviceDef

	for _, pkg := range pkgs {
		matches, err := scanServiceNames(pkg.Dir)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", pkg.ImportPath, err)
		}
		for _, serviceName := range matches {
			if seenService[serviceName] {
				continue
			}
			if isGatewayExcludedServiceName(serviceName) {
				continue
			}
			if gatewayExcludedServices[serviceName] {
				continue
			}
			seenService[serviceName] = true
			services = append(services, serviceDef{
				ServiceName: serviceName,
				EnvKey:      envKeyFromServiceName(serviceName),
				ImportPath:  pkg.ImportPath,
			})
		}
	}

	sort.Slice(services, func(i, j int) bool {
		if services[i].EnvKey == services[j].EnvKey {
			return services[i].ServiceName < services[j].ServiceName
		}
		return services[i].EnvKey < services[j].EnvKey
	})
	return services, nil
}

func scanServiceNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var services []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		for _, m := range serviceNameConstRe.FindAllStringSubmatch(string(data), -1) {
			if len(m) < 3 {
				continue
			}
			name := strings.TrimSpace(m[2])
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			services = append(services, name)
		}
	}
	sort.Strings(services)
	return services, nil
}

func isGatewayExcludedServiceName(fullName string) bool {
	parts := strings.Split(fullName, ".")
	if len(parts) == 0 {
		return false
	}
	serviceName := parts[len(parts)-1]
	return strings.HasPrefix(serviceName, "Internal") || strings.HasPrefix(serviceName, "Admin")
}

func envKeyFromServiceName(fullName string) string {
	parts := strings.Split(fullName, ".")
	svc := parts[len(parts)-1]
	svc = strings.TrimSuffix(svc, "Service")
	svc = regexp.MustCompile(`([a-z0-9])([A-Z])`).ReplaceAllString(svc, "${1}_${2}")
	svc = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`).ReplaceAllString(svc, "${1}_${2}")
	return strings.ToUpper(svc)
}

func writeGeneratedFile(path string, services []serviceDef) error {
	importSet := make(map[string]bool)
	for _, s := range services {
		importSet[s.ImportPath] = true
	}
	imports := make([]string, 0, len(importSet))
	for imp := range importSet {
		imports = append(imports, imp)
	}
	sort.Strings(imports)

	var b strings.Builder
	b.WriteString("// Code generated by tools/registrygen; DO NOT EDIT.\n")
	b.WriteString("package gateway\n\n")
	b.WriteString("import (\n")
	for _, imp := range imports {
		b.WriteString(fmt.Sprintf("\t_ %q\n", imp))
	}
	b.WriteString(")\n\n")
	b.WriteString("// StaticServiceRoutes is the compile-time gateway routing catalog.\n")
	b.WriteString("// Internal services are intentionally excluded.\n")
	b.WriteString("func StaticServiceRoutes() []ServiceRoute {\n")
	b.WriteString("\treturn []ServiceRoute{\n")
	for _, s := range services {
		b.WriteString(fmt.Sprintf("\t\t{ServiceName: %q, EnvKey: %q},\n", s.ServiceName, s.EnvKey))
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return fmt.Errorf("gofmt generated source: %w", err)
	}
	return os.WriteFile(path, formatted, 0o644)
}
