package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		// The pricing cache is shared by all viewers. Rebuild group lists
		// without changing the cached variants or revealing other groups.
		item.EnableGroup = usablePricingGroups(item.EnableGroup, usableGroup)
		if len(item.EnableGroup) == 0 {
			continue
		}
		if !item.OrdinaryPricing {
			item.OrdinaryPricingGroups = nil
		} else if item.OrdinaryPricingGroups != nil {
			item.OrdinaryPricingGroups = usablePricingGroups(item.OrdinaryPricingGroups, usableGroup)
			item.OrdinaryPricing = len(item.OrdinaryPricingGroups) > 0
		}
		variants := item.BillingPluginVariants
		if len(variants) == 0 {
			filtered = append(filtered, item)
			continue
		}
		item.BillingPluginVariants = nil
		for _, variant := range variants {
			if variant.EnableGroups != nil {
				variant.EnableGroups = usablePricingGroups(variant.EnableGroups, usableGroup)
				if len(variant.EnableGroups) == 0 {
					// Preserve field units for historical logs without offering
					// this provider's price or disclosing its channel groups.
					if item.BillingPluginUsageSchemas == nil {
						item.BillingPluginUsageSchemas = make(map[string]map[string]jsplugin.UsageFieldSchema)
					}
					item.BillingPluginUsageSchemas[variant.PluginKey] = variant.BillingUsageSchema
					continue
				}
			}
			item.BillingPluginVariants = append(item.BillingPluginVariants, variant)
		}
		// Clearing a task expression must not expose a saved per-request
		// price when no remaining channel offers an ordinary quote.
		if len(item.BillingPluginVariants) == 0 && !item.OrdinaryPricing {
			item.BillingMode = ""
			item.BillingExpr = ""
			item.QuotaType = 0
			item.ModelPrice = 0
			item.PriceUnavailable = true
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func getVisiblePricing(c *gin.Context) ([]model.Pricing, map[string]string, string, bool) {
	allPricing := model.GetPricing()
	pricing := allPricing
	userId, exists := c.Get("id")
	var group string
	hasUser := false
	if exists {
		user, err := model.GetUserCache(userId.(int))
		if err == nil {
			if len(user.Groups) > 0 {
				group = user.Groups[0]
			}
			usableGroup := service.GetAuthorizedUserGroups(user.Groups)
			pricing = filterPricingByUsableGroups(pricing, usableGroup)
			// A routed source model may have no native ability in the user's
			// groups; it is still a public model when an enabled route exposes it.
			routeSources, routeErr := model.GetEnabledUserModelRouteSources(user.Id, user.Groups)
			if routeErr == nil && len(routeSources) > 0 {
				visible := make(map[string]struct{}, len(pricing))
				for _, item := range pricing {
					visible[item.ModelName] = struct{}{}
				}
				for _, source := range routeSources {
					if _, exists := visible[source]; exists {
						continue
					}
					for _, item := range allPricing {
						if item.ModelName == source {
							pricing = append(pricing, item)
							visible[source] = struct{}{}
							break
						}
					}
				}
			}
			if user.Role != common.RoleRootUser && user.ModelLimitsEnabled {
				allowed := make(map[string]struct{}, len(user.ModelLimits))
				for _, modelName := range user.ModelLimits {
					modelName = strings.TrimSpace(modelName)
					if modelName == "" {
						continue
					}
					allowed[modelName] = struct{}{}
					allowed[ratio_setting.FormatMatchingModelName(modelName)] = struct{}{}
				}
				filtered := make([]model.Pricing, 0, len(pricing))
				for _, item := range pricing {
					if _, exists := allowed[item.ModelName]; exists {
						filtered = append(filtered, item)
						continue
					}
					if _, exists := allowed[ratio_setting.FormatMatchingModelName(item.ModelName)]; exists {
						filtered = append(filtered, item)
					}
				}
				pricing = filtered
			}
			if user.Role != common.RoleRootUser && user.ModelBlocklistEnabled {
				blocked := make(map[string]struct{}, len(user.ModelBlocklist))
				for _, modelName := range user.ModelBlocklist {
					modelName = strings.TrimSpace(modelName)
					if modelName == "" {
						continue
					}
					blocked[modelName] = struct{}{}
					blocked[ratio_setting.FormatMatchingModelName(modelName)] = struct{}{}
				}
				filtered := make([]model.Pricing, 0, len(pricing))
				for _, item := range pricing {
					if _, denied := blocked[item.ModelName]; denied {
						continue
					}
					if _, denied := blocked[ratio_setting.FormatMatchingModelName(item.ModelName)]; denied {
						continue
					}
					filtered = append(filtered, item)
				}
				pricing = filtered
			}
			return pricing, usableGroup, group, true
		}
	}

	usableGroup := service.GetAuthorizedUserGroups([]string{"default"})
	pricing = filterPricingByUsableGroups(pricing, usableGroup)
	return pricing, usableGroup, group, hasUser
}

func usablePricingGroups(groups []string, usable map[string]string) []string {
	visible := make([]string, 0, len(groups))
	for _, group := range groups {
		if _, ok := usable[group]; ok || group == "all" {
			visible = append(visible, group)
		}
	}
	return visible
}

func GetPricing(c *gin.Context) {
	pricing, usableGroup, userGroup, hasUser := getVisiblePricing(c)
	autoGroups := service.GetUserAutoGroups([]string{"default"})
	if hasUser {
		if userID, ok := c.Get("id"); ok {
			if user, err := model.GetUserCache(userID.(int)); err == nil {
				autoGroups = service.GetUserAutoGroups(user.Groups)
			}
		}
	}
	groupRatio := ratio_setting.GetGroupRatioCopy()
	for group := range groupRatio {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
			continue
		}
		if userGroup != "" {
			if ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group); ok {
				groupRatio[group] = ratio
			}
		}
	}

	c.JSON(200, gin.H{
		"success":            true,
		"data":               pricing,
		"vendors":            model.GetVendors(),
		"group_ratio":        groupRatio,
		"usable_group":       usableGroup,
		"supported_endpoint": model.GetSupportedEndpointMap(),
		"auto_groups":        autoGroups,
		"model_order":        service.BuildModelSquareOrder(pricing),
		"pricing_version":    "a42d372ccf0b5dd13ecf71203521f9d2",
	})
}

type modelSquareUsage struct {
	ModelName  string `json:"model_name"`
	Icon       string `json:"icon,omitempty"`
	VendorName string `json:"vendor_name,omitempty"`
	VendorIcon string `json:"vendor_icon,omitempty"`
	Requests   int64  `json:"requests"`
	Tokens     int64  `json:"tokens"`
}

// GetModelSquareUsage lists every model of the model square, whichever group
// can see it, with its usage for the order preview.
func GetModelSquareUsage(c *gin.Context) {
	days := c.DefaultQuery("days", "7")
	if err := operation_setting.ValidateModelSquareOption("model_square_setting.sort_days", days); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	dayCount, _ := strconv.Atoi(days)
	totals, err := service.GetModelUsageTotals(dayCount)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	usage := make(map[string]model.ModelUsageTotal, len(totals))
	for _, total := range totals {
		usage[total.ModelName] = total
	}
	pricing := model.GetPricing()
	vendors := make(map[int]model.PricingVendor)
	for _, vendor := range model.GetVendors() {
		vendors[vendor.ID] = vendor
	}
	rows := make([]modelSquareUsage, 0, len(pricing))
	for _, item := range pricing {
		vendor := vendors[item.VendorID]
		total := usage[item.ModelName]
		rows = append(rows, modelSquareUsage{
			ModelName:  item.ModelName,
			Icon:       item.Icon,
			VendorName: vendor.Name,
			VendorIcon: vendor.Icon,
			Requests:   total.Requests,
			Tokens:     total.Tokens,
		})
	}
	common.ApiSuccess(c, rows)
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": common.TranslateMessage(c, i18n.MsgModelResetSuccess),
	})
}
