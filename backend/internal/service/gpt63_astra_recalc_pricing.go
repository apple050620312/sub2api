package service

import (
	"context"
	"math"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

type gpt63AstraUsage struct {
	UsageLog
	ChannelBillingSource string
	AccountPlatform      string
	Tokens               UsageTokens
	OldCost              CostBreakdown
}

func isGPT63AstraBillingModel(model string) bool {
	if openai.GPT63ModelID(model) != "" {
		return true
	}
	base, ok := normalizePricingModelNameForLookup(model)
	return ok && openai.GPT63ModelID(base) != ""
}

// OpenAI RecordUsage logs result.Model (the forwarded request name), the original
// RequestedModel, and the sent UpstreamModel. It does not persist the selected
// billing candidate. Reconstruct the primary candidate from the recorded channel's
// billing policy and the recorded mapping. An account mapping normally bills the
// upstream name, while requested/channel_mapped can explicitly override that name.
func (row *gpt63AstraUsage) billingModels() (primary, upstream string) {
	requested := firstNonEmpty(row.RequestedModel, row.Model)
	upstream = firstNonEmpty(optionalStringValue(row.UpstreamModel), row.Model)
	switch row.ChannelBillingSource {
	case BillingModelSourceRequested:
		return requested, upstream
	case BillingModelSourceChannelMapped:
		if !strings.EqualFold(strings.TrimSpace(row.Model), strings.TrimSpace(requested)) {
			return row.Model, upstream
		}
		// In a three-part chain, the middle hop is the recorded channel mapping.
		if original, mapped, ok := strings.Cut(optionalStringValue(row.ModelMappingChain), "→"); ok &&
			strings.EqualFold(original, requested) {
			if channelModel, _, ok := strings.Cut(mapped, "→"); ok {
				return channelModel, upstream
			}
		}
	}
	return upstream, upstream
}

func (row *gpt63AstraUsage) costInput(ctx context.Context, resolver *ModelPricingResolver, group *Group, model string) CostInput {
	input := CostInput{
		Ctx: ctx, Model: model, Group: group, Tokens: row.Tokens, Resolver: resolver,
		RateMultiplier: row.RateMultiplier, ServiceTier: optionalStringValue(row.ServiceTier),
		ReasoningEffort: optionalStringValue(row.ReasoningEffort), PricingAt: row.CreatedAt,
		DisableModelLongContextPricing: !row.LongContextBillingApplied,
	}
	if group != nil {
		input.GroupID = &group.ID
	}
	input.Resolved = resolver.Resolve(ctx, PricingInput{Model: model, Group: group, GroupID: input.GroupID})
	if row.LongContextBillingApplied {
		// Replay a surcharge that was actually applied, even if the switch changed.
		input.LongContextBillingEnabled = &row.LongContextBillingApplied
	}
	return input
}

// The fallback card for 6.2 Astra was also the 6.3 Astra default before the
// price cut. Apply today's 6.3 model policy to that card for historical evidence.
func (row *gpt63AstraUsage) previousDefaultCost(billing *BillingService, longContext bool) *CostBreakdown {
	pricing := billing.applyModelSpecificPricingPolicy("gpt-6.3-astra", billing.fallbackPrices["gpt-6.2-astra"])
	return billing.computeTokenBreakdown(pricing, row.Tokens, 1, optionalStringValue(row.ServiceTier), longContext)
}

func (row *gpt63AstraUsage) resolvedBillingModel(ctx context.Context, billing *BillingService, resolver *ModelPricingResolver, group *Group) (model string, ambiguous bool) {
	primary, upstream := row.billingModels()
	if group != nil && group.Platform == PlatformComposite && !strings.EqualFold(primary, upstream) {
		if !compositeAliasHasExplicitChannelPrice(row.costInput(ctx, resolver, group, primary).Resolved, primary) {
			primary = upstream
		}
	}

	response := optionalStringValue(row.UpstreamResponseModel)
	if row.ChannelBillingSource == BillingModelSourceResponse && response != "" &&
		isGPT63AstraBillingModel(response) != isGPT63AstraBillingModel(primary) {
		// A response declaration only wins when live billing accepted its price.
		// The old components can identify a default-rate 6.3 bill unless the other
		// model can also account for the same components (e.g. 6.2 Astra).
		astra, other := response, primary
		if isGPT63AstraBillingModel(primary) {
			astra, other = primary, response
		}
		otherCost, err := billing.CalculateCostUnified(row.costInput(ctx, resolver, group, other))
		if err == nil && sameGPT63TokenCosts(otherCost, &row.OldCost) {
			return "", sameGPT63TokenCosts(row.previousDefaultCost(billing, row.LongContextBillingApplied), &row.OldCost)
		}
		if sameGPT63TokenCosts(row.previousDefaultCost(billing, row.LongContextBillingApplied), &row.OldCost) {
			return astra, false
		}
		return "", true
	}
	if isGPT63AstraBillingModel(primary) {
		return primary, false
	}
	// An unpriced public alias falls through to the concrete model at billing.
	// Require the old default components as evidence when inferring that fallback.
	if isGPT63AstraBillingModel(upstream) {
		pricing := row.costInput(ctx, resolver, group, primary).Resolved
		if pricing.Mode == BillingModeToken && pricing.BasePricing == nil &&
			sameGPT63TokenCosts(row.previousDefaultCost(billing, row.LongContextBillingApplied), &row.OldCost) {
			return upstream, false
		}
	}
	return "", false
}

// PostgreSQL persists these costs as NUMERIC(20,10). Compare at that precision
// so replaying an already corrected row yields no refund from float drift.
func gpt63USD(amount float64) float64 {
	const scale = 1e10
	return math.Round(amount*scale) / scale
}

func sameGPT63TokenCosts(a, b *CostBreakdown) bool {
	return gpt63USD(a.InputCost) == gpt63USD(b.InputCost) &&
		gpt63USD(a.OutputCost) == gpt63USD(b.OutputCost) &&
		gpt63USD(a.CacheReadCost) == gpt63USD(b.CacheReadCost) &&
		gpt63USD(a.CacheCreationCost) == gpt63USD(b.CacheCreationCost) &&
		gpt63USD(a.ImageInputCost) == gpt63USD(b.ImageInputCost) &&
		gpt63USD(a.ImageOutputCost) == gpt63USD(b.ImageOutputCost)
}

func gpt63TokenTotal(cost *CostBreakdown) float64 {
	return cost.InputCost + cost.OutputCost + cost.CacheCreationCost + cost.CacheReadCost + cost.ImageInputCost + cost.ImageOutputCost
}

// Only token pricing changed. Preserve any non-token amount (such as a search
// surcharge) and the historical effective customer multiplier. The stored tier
// is the upstream tier, so use the old charge to identify Free Fast.
func (row *gpt63AstraUsage) reprice(ctx context.Context, billing *BillingService, resolver *ModelPricingResolver, group *Group, model string) (*CostBreakdown, error) {
	input := row.costInput(ctx, resolver, group, model)
	if input.Resolved.Mode != BillingModeToken {
		return nil, nil
	}
	cost, err := billing.CalculateCostUnified(input)
	if err != nil || sameGPT63TokenCosts(cost, &row.OldCost) {
		return nil, err
	}

	oldTokens := gpt63TokenTotal(&row.OldCost)
	newTokens := cost.TotalCost
	addOn := row.OldCost.TotalCost - oldTokens
	// Six rounded components plus the independently rounded total can differ
	// by several units at the last stored decimal.
	if addOn < 4e-10 {
		addOn = 0
		oldTokens = row.OldCost.TotalCost
	}
	cost.TotalCost = gpt63USD(newTokens + addOn)

	oldChargeBase, newChargeBase := oldTokens, newTokens
	switch normalizeBillingServiceTier(input.ServiceTier) {
	case "priority", "fast":
		input.ServiceTier = ""
		standard, err := billing.CalculateCostUnified(input)
		if err != nil {
			return nil, err
		}
		// Text and cache tiers double. Explicit image rates may be tier-flat.
		atStandard := func(old, standard, priority float64) float64 {
			if priority <= 0 {
				return old / 2
			}
			return old * (standard / priority)
		}
		oldStandard := (oldTokens-row.OldCost.ImageInputCost-row.OldCost.ImageOutputCost)/2 +
			atStandard(row.OldCost.ImageInputCost, standard.ImageInputCost, cost.ImageInputCost) +
			atStandard(row.OldCost.ImageOutputCost, standard.ImageOutputCost, cost.ImageOutputCost)
		chargedTokens := row.OldCost.ActualCost - addOn*row.RateMultiplier
		if math.Abs(chargedTokens-oldStandard*row.RateMultiplier) < math.Abs(chargedTokens-oldTokens*row.RateMultiplier) {
			oldChargeBase, newChargeBase = oldStandard, standard.TotalCost
		}
	}

	rate := row.RateMultiplier
	if addOn == 0 && oldChargeBase > 0 {
		// rate_multiplier is stored with fewer decimals than ActualCost.
		rate = row.OldCost.ActualCost / oldChargeBase
	}
	if row.OldCost.ActualCost > 0 || oldChargeBase == 0 {
		cost.ActualCost = gpt63USD(math.Max(0, row.OldCost.ActualCost+(newChargeBase-oldChargeBase)*rate))
	} else {
		// Keep the recorded zero for free/failed charges.
		cost.ActualCost = 0
	}
	return cost, nil
}

func (row *gpt63AstraUsage) repriceAccountStats(billing *BillingService, channel *Channel, group *Group, cost *CostBreakdown) *float64 {
	// Null uses total_cost × the stored account multiplier at read time.
	original := row.AccountStatsCost
	if original == nil || channel == nil || group == nil {
		return original
	}
	upstream := firstNonEmpty(optionalStringValue(row.UpstreamModel), row.Model)
	if tryCustomRules(channel, row.AccountID, group.ID, group.Platform, upstream, row.Tokens, max(row.ImageCount, 1), optionalStringValue(row.ReasoningEffort)) != nil {
		return original
	}
	if channel.ApplyPricingToAccountStats && gpt63USD(*original) == row.OldCost.TotalCost {
		return &cost.TotalCost
	}
	if isGPT63AstraBillingModel(upstream) {
		for _, longContext := range []bool{false, true} {
			if gpt63USD(row.previousDefaultCost(billing, longContext).TotalCost) == gpt63USD(*original) {
				if stats := tryModelFilePricing(billing, upstream, row.Tokens, optionalStringValue(row.ServiceTier), row.CreatedAt, longContext, optionalStringValue(row.ReasoningEffort)); stats != nil {
					return stats
				}
			}
		}
	}
	return original
}
