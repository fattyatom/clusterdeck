package release

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	RoleLabel   = "clusterdeck.io/role"
	RoleRelease = "release"
	envLabel    = "clusterdeck.io/env"
	recordKey   = "release.json"
	namePrefix  = "release-"
)

// Stored is a record with the version it was read at, so that a write never
// overwrites a change it has not seen.
type Stored struct {
	Release Release
	Version string
}

type Store interface {
	List(ctx context.Context, namespace string) ([]Stored, error)
	// Save creates the record, or replaces the one read as old.
	Save(ctx context.Context, namespace string, r Release, old *Stored) error
	Delete(ctx context.Context, namespace, id string) error
}

// ConfigMaps keeps each release in a ConfigMap of its own.
type ConfigMaps struct{ Core kubernetes.Interface }

func (c ConfigMaps) List(ctx context.Context, namespace string) ([]Stored, error) {
	list, err := c.Core.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{LabelSelector: RoleLabel + "=" + RoleRelease})
	if err != nil {
		return nil, err
	}
	out := make([]Stored, 0, len(list.Items))
	for _, cm := range list.Items {
		var r Release
		if json.Unmarshal([]byte(cm.Data[recordKey]), &r) != nil || cm.Name != namePrefix+r.ID {
			continue
		}
		out = append(out, Stored{Release: r, Version: cm.ResourceVersion})
	}
	return out, nil
}

func (c ConfigMaps) Save(ctx context.Context, namespace string, r Release, old *Stored) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("release %s: %w", r.ID, err)
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: namePrefix + r.ID, Namespace: namespace,
			Labels: map[string]string{RoleLabel: RoleRelease, envLabel: r.Env},
		},
		Data: map[string]string{recordKey: string(raw)},
	}
	if old == nil {
		_, err = c.Core.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		cm.ResourceVersion = old.Version
		_, err = c.Core.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	return err
}

func (c ConfigMaps) Delete(ctx context.Context, namespace, id string) error {
	return c.Core.CoreV1().ConfigMaps(namespace).Delete(ctx, namePrefix+id, metav1.DeleteOptions{})
}
