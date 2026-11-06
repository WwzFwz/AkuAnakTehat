// Package kubernetes reads pod placement from the Kubernetes API without client-go,
// which would add tens of megabytes for one list call.
package kubernetes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"example.com/akuanaktehat/aggregator/internal/application/audit"
	"example.com/akuanaktehat/aggregator/internal/observability"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	apiServer         = "https://kubernetes.default.svc"
	// ShardLabel marks every PostgreSQL pod with its unit name, for example shard-2.
	ShardLabel = "bnpb.io/shard"
	// RoleLabel is the label Patroni writes; role itself stays reserved for Tester Agent.
	RoleLabel = "patroni-role"
)

// PodLocator lists the PostgreSQL pods of a shard.
type PodLocator struct {
	namespace string
	token     string
	http      *http.Client
}

// NewPodLocator reads the in-cluster service account. It fails outside a pod.
func NewPodLocator(namespace string, timeout time.Duration) (*PodLocator, error) {
	token, err := os.ReadFile(serviceAccountDir + "/token")
	if err != nil {
		return nil, errors.New("service account token unavailable")
	}
	ca, err := os.ReadFile(serviceAccountDir + "/ca.crt")
	if err != nil {
		return nil, errors.New("service account CA unavailable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid service account CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	return &PodLocator{namespace: namespace, token: strings.TrimSpace(string(token)), http: &http.Client{Timeout: timeout, Transport: transport}}, nil
}

// Copies returns the ready copies of unit with their node and Patroni role.
func (l *PodLocator) Copies(ctx context.Context, unit string) (copies []audit.Copy, complete bool, resultErr error) {
	started := time.Now()
	defer func() { observability.Outbound(ctx, "kubernetes", "list_pods", started, resultErr) }()
	pods, err := l.list(ctx, unit)
	if err != nil {
		return nil, false, err
	}
	complete = len(pods) >= 2
	for _, pod := range pods {
		if !pod.ready() {
			complete = false
			continue
		}
		copies = append(copies, audit.Copy{Node: pod.Spec.NodeName, Unit: copyName(unit, pod.Metadata.Name), Role: roleOf(pod)})
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i].Unit < copies[j].Unit })
	return copies, complete, nil
}

func (l *PodLocator) list(ctx context.Context, unit string) ([]pod, error) {
	selector := url.QueryEscape(ShardLabel + "=" + unit)
	address := fmt.Sprintf("%s/api/v1/namespaces/%s/pods?labelSelector=%s", apiServer, url.PathEscape(l.namespace), selector)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+l.token)
	res, err := l.http.Do(req)
	if err != nil {
		return nil, errors.New("kubernetes API unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kubernetes API status %d", res.StatusCode)
	}
	var body struct{ Items []pod }
	if err = json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, errors.New("invalid kubernetes API response")
	}
	return body.Items, nil
}

type pod struct {
	Metadata struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		NodeName string `json:"nodeName"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

func (p pod) ready() bool {
	for _, condition := range p.Status.Conditions {
		if condition.Type == "Ready" {
			return condition.Status == "True"
		}
	}
	return false
}

func roleOf(p pod) string {
	switch p.Metadata.Labels[RoleLabel] {
	case "master", "primary":
		return "primary"
	}
	return "replica"
}

// copyName maps StatefulSet ordinals to unit names: ordinal 0 is shard-2, ordinal 1 is shard-2-r1.
func copyName(unit, podName string) string {
	ordinal := podName[strings.LastIndex(podName, "-")+1:]
	if ordinal == "0" {
		return unit
	}
	return unit + "-r" + ordinal
}

// StaticTopology serves Compose and CI, where every shard is one container.
type StaticTopology struct{ Node string }

func (s StaticTopology) Copies(_ context.Context, unit string) ([]audit.Copy, bool, error) {
	return []audit.Copy{{Node: s.Node, Unit: unit, Role: "primary"}}, true, nil
}
