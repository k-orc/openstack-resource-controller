/*
Copyright The ORC Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	orcv1alpha1 "github.com/k-orc/openstack-resource-controller/v3/api/v1alpha1"
	"github.com/k-orc/openstack-resource-controller/v3/internal/scope"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	exitCode := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(exitCode)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("orc-preflight", flag.ContinueOnError)
	flags.SetOutput(stderr)
	from := flags.String("from", "", "Source ORC release (required)")
	to := flags.String("to", "", "Target ORC release (required)")
	kubeconfig := flags.String("kubeconfig", "", "Path to the kubeconfig file")
	kubeContext := flags.String("context", "", "Kubeconfig context to inspect")
	defaultCA := flags.String("default-ca-certs", "", "Path to the default OpenStack CA certificate bundle")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *from == "" || *to == "" {
		flags.Usage()
		return 2
	}

	result := newReport(*from, *to)
	checks, supported := migrations[upgradePath{from: *from, to: *to}]
	if !supported {
		result.add(finding{Status: blocked, Message: "Unsupported upgrade path"})
		return printReport(stdout, stderr, result)
	}

	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	loadingRules.ExplicitPath = *kubeconfig
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, &clientcmd.ConfigOverrides{
		CurrentContext: *kubeContext,
	}).ClientConfig()
	if err != nil {
		result.add(finding{Status: blocked, Message: fmt.Sprintf("Load kubeconfig: %v", err)})
		return printReport(stdout, stderr, result)
	}
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if err := orcv1alpha1.AddToScheme(scheme); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	k8s, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		result.add(finding{Status: blocked, Message: fmt.Sprintf("Create Kubernetes client: %v", err)})
		return printReport(stdout, stderr, result)
	}

	var caCerts []byte
	if *defaultCA != "" {
		caCerts, err = os.ReadFile(*defaultCA)
		if err != nil {
			result.add(finding{Status: blocked, Message: fmt.Sprintf("Read default OpenStack CA bundle: %v", err)})
			return printReport(stdout, stderr, result)
		}
	}
	scan(ctx, k8s, scope.NewFactory(32, caCerts), checks, &result)
	return printReport(stdout, stderr, result)
}

func printReport(stdout, stderr io.Writer, result report) int {
	out, err := yaml.Marshal(result)
	if err == nil {
		_, err = stdout.Write(out)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	switch result.Status {
	case ready:
		return 0
	case actionRequired:
		return 1
	default:
		return 2
	}
}
