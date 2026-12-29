package service

import (
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"net"
	"net/url"
	"strings"
)

func resolveEffectiveScope(globalScope domain.ScopePolicy, reqDomains, reqCIDRs []string) (domain.ScopePolicy, error) {
	if !globalScope.EnforceScope {
		if len(reqDomains) == 0 && len(reqCIDRs) == 0 {
			return globalScope, nil
		}
		return domain.ScopePolicy{
			EnforceScope:   true,
			AllowedDomains: reqDomains,
			AllowedCIDRs:   reqCIDRs,
		}, nil
	}

	effective := domain.ScopePolicy{
		EnforceScope:   true,
		AllowedDomains: append([]string{}, globalScope.AllowedDomains...),
		AllowedCIDRs:   append([]string{}, globalScope.AllowedCIDRs...),
	}

	if len(reqDomains) > 0 {
		narrowed := make([]string, 0, len(reqDomains))
		for _, raw := range reqDomains {
			d := strings.ToLower(strings.TrimSpace(raw))
			if d == "" {
				continue
			}
			probeHost := d
			if d == "*" {
				if !containsExact(globalScope.AllowedDomains, "*") {
					return effective, domain.NewValidationError("禁止通配放宽全局 Scope 白名单（不允许 '*'）")
				}
			} else {
				if strings.HasPrefix(d, "*.") {
					probeHost = "probe." + d[2:]
				}
				if err := globalScope.ValidateHost(probeHost, probeHost); err != nil {
					return effective, domain.NewValidationError("请求的域名范围 %q 超出全局 Scope 白名单上限: %v", d, err)
				}
			}
			narrowed = append(narrowed, d)
		}
		if len(narrowed) > 0 {
			effective.AllowedDomains = narrowed
		}
	}

	if len(reqCIDRs) > 0 {
		narrowed := make([]string, 0, len(reqCIDRs))
		for _, raw := range reqCIDRs {
			c := strings.TrimSpace(raw)
			if c == "" {
				continue
			}
			if !isCIDRWithinGlobalScope(c, globalScope) {
				return effective, domain.NewValidationError("请求的网段 %q 超出全局 Scope 白名单上限", c)
			}
			narrowed = append(narrowed, c)
		}
		if len(narrowed) > 0 {
			effective.AllowedCIDRs = narrowed
		}
	}

	return effective, nil
}

func isCIDRWithinGlobalScope(candidate string, globalScope domain.ScopePolicy) bool {
	if strings.Contains(candidate, "/") {
		ip, ipNet, err := net.ParseCIDR(candidate)
		if err != nil {
			return false
		}
		if globalScope.ValidateHost(ip.String(), ip.String()) != nil {
			return false
		}
		// Check last address in subnet is also permitted by globalScope.
		lastIP := make(net.IP, len(ipNet.IP))
		for i := range ipNet.IP {
			lastIP[i] = ipNet.IP[i] | ^ipNet.Mask[i]
		}
		return globalScope.ValidateHost(lastIP.String(), lastIP.String()) == nil
	}
	ip := net.ParseIP(candidate)
	if ip == nil {
		return false
	}
	return globalScope.ValidateHost(ip.String(), ip.String()) == nil
}

func validatePlanTargetsAgainstScope(scope domain.ScopePolicy, req harness.StagedQAPlanRequest) error {
	if !scope.EnforceScope {
		return nil
	}
	if strings.TrimSpace(req.TargetURL) != "" {
		if err := scope.ValidateURL(req.TargetURL); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.ProbeURL) != "" {
		if err := scope.ValidateURL(req.ProbeURL); err != nil {
			return err
		}
	}
	for _, t := range req.Tasks {
		for _, u := range domain.ExtractURLsFromText(t.Task) {
			if err := scope.ValidateURL(u); err != nil {
				return err
			}
		}
	}
	for _, st := range req.Stages {
		for _, t := range st.Tasks {
			for _, u := range domain.ExtractURLsFromText(t.Task) {
				if err := scope.ValidateURL(u); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func resolveProbeURL(targetURL, explicitProbeURL, probePath string) string {
	if p := strings.TrimSpace(explicitProbeURL); p != "" {
		return p
	}
	base := strings.TrimSpace(targetURL)
	if base == "" {
		return ""
	}
	pp := strings.TrimSpace(probePath)
	if pp == "" {
		return base
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	if strings.HasPrefix(pp, "/") {
		u.Path = pp
	} else {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + pp
	}
	return u.String()
}

func allocateTenantID(pool []string, shortRunID string, slot int) string {
	if slot >= 0 && slot < len(pool) {
		return pool[slot]
	}
	return fmt.Sprintf("qa-tenant-%s-%02d", shortRunID, slot+1)
}

func sanitizeSlug(raw string) string {
	s := nonSlugRe.ReplaceAllString(strings.TrimSpace(raw), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "specialist"
	}
	if len(s) > 32 {
		return s[:32]
	}
	return strings.ToLower(s)
}

func containsExact(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}
