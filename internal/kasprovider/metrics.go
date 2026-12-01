// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// MetricsNamespace prefixes every metric the webhook exports.
const MetricsNamespace = "allinkl_webhook"

// KAS actions the provider calls; they are the action label values.
const (
	actionGetDomains = "get_domains"
	actionGetDNS     = "get_dns_settings"
	actionAddDNS     = "add_dns_settings"
	actionUpdateDNS  = "update_dns_settings"
	actionDeleteDNS  = "delete_dns_settings"
)

// Provider operations external-dns calls; they are the operation label values.
const (
	opRecords      = "records"
	opApplyChanges = "apply_changes"
)

// metrics are the provider's Prometheus collectors. The names are part of the
// webhook's interface — dashboards and alerts depend on them.
type metrics struct {
	kasRequests *prometheus.CounterVec
	kasDuration *prometheus.HistogramVec
	operations  *prometheus.CounterVec
}

// newMetrics creates the collectors and registers them with reg, unless reg
// is nil. Every label combination starts at zero, so a rate or an alert on
// errors works before the first error happens.
func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		kasRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: MetricsNamespace,
			Name:      "kas_requests_total",
			Help:      "KAS API calls by action and result (success or error).",
		}, []string{"action", "result"}),
		kasDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: MetricsNamespace,
			Name:      "kas_request_duration_seconds",
			Help:      "Duration of KAS API calls by action, including the wait for the flood-protection delay of the previous call.",
			Buckets:   []float64{0.1, 0.25, 0.5, 1, 2, 3, 5, 10, 30, 60},
		}, []string{"action"}),
		operations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: MetricsNamespace,
			Name:      "operations_total",
			Help:      "Records and ApplyChanges calls from external-dns by operation and result (success or error).",
		}, []string{"operation", "result"}),
	}
	for _, a := range []string{actionGetDomains, actionGetDNS, actionAddDNS, actionUpdateDNS, actionDeleteDNS} {
		m.kasRequests.WithLabelValues(a, "success")
		m.kasRequests.WithLabelValues(a, "error")
		m.kasDuration.WithLabelValues(a)
	}
	for _, op := range []string{opRecords, opApplyChanges} {
		m.operations.WithLabelValues(op, "success")
		m.operations.WithLabelValues(op, "error")
	}
	if reg != nil {
		reg.MustRegister(m.kasRequests, m.kasDuration, m.operations)
	}
	return m
}

// kas runs one KAS call and records its result and duration. The duration
// includes the flood-protection wait inside kasapi, which is the main cost of
// a sync.
func (m *metrics) kas(action string, call func() error) error {
	start := time.Now()
	err := call()
	m.kasDuration.WithLabelValues(action).Observe(time.Since(start).Seconds())
	m.kasRequests.WithLabelValues(action, result(err)).Inc()
	return err
}

// operation counts one Records or ApplyChanges call.
func (m *metrics) operation(op string, err error) {
	m.operations.WithLabelValues(op, result(err)).Inc()
}

func result(err error) string {
	if err != nil {
		return "error"
	}
	return "success"
}
