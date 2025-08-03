package middleware

import (
	"fmt"
	"time"

	"github.com/prometheus/common/model"
)

type utf8Compat struct {
	metricNames        map[string]string
	reverseMetricNames map[string]string
}

func UTF8Compat() LabelMapping {
	return &utf8Compat{
		metricNames:        make(map[string]string),
		reverseMetricNames: make(map[string]string),
	}
}

func (u *utf8Compat) Apply(
	name model.LabelName,
	value model.LabelValue,
) (model.LabelName, model.LabelValue, error) {
	if name == "__name__" && !model.IsValidLegacyMetricName(string(value)) {
		if existing, ok := u.metricNames[string(value)]; ok {
			fmt.Printf("Applied mapping %q -> %q\n", value, existing)
			return name, model.LabelValue(existing), nil
		}

		newName := fmt.Sprintf("series_%d", time.Now().Unix())
		fmt.Printf("New mapping %q -> %q\n", value, newName)
		u.metricNames[string(value)] = newName
		u.reverseMetricNames[newName] = string(value)
		return name, model.LabelValue(newName), nil
	}
	return name, value, nil
}

func (u *utf8Compat) Reverse(
	name model.LabelName,
	value model.LabelValue,
) (model.LabelName, model.LabelValue, error) {
	if name == "__name__" {
		newName, ok := u.reverseMetricNames[string(value)]
		if ok {
			fmt.Printf("Applied reverse mapping %q -> %q\n", value, newName)
			return name, model.LabelValue(newName), nil
		}
	}
	return name, value, nil
}
