package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm/clause"
	"slices"
	"strings"
)

// Per-route protocols come from that route's enabled abilities/channels, never
// the cross-group endpoint union exposed by the general pricing page.
func ShtabiumRouteModels(group string) (map[string][]string, error) {
	var abilities []AbilityWithChannel
	err := DB.Table("abilities").Select("abilities.*, channels.type as channel_type").Joins("JOIN channels ON channels.id = abilities.channel_id").Where("abilities."+commonGroupCol+" = ? AND abilities.enabled = ? AND channels.status = ?", group, true, common.ChannelStatusEnabled).Scan(&abilities).Error
	if err != nil {
		return nil, err
	}
	configs := loadPricingAdvancedCustomConfigs(abilities)
	result := map[string][]string{}
	for _, ability := range abilities {
		if _, ok := result[ability.Model]; !ok {
			result[ability.Model] = []string{}
		}
		if ability.ChannelType == constant.ChannelTypeTaskPlugin {
			continue
		}
		endpoints := getPricingEndpointTypesForAbility(ability, configs)
		// The pricing page lists preferred endpoints. Hosted admission must also
		// expose the Responses entrypoint implemented by these native adaptors.
		// Custom routes retain their exact configured endpoint restrictions;
		// AWS/Vertex and other unimplemented Responses adaptors are not promoted.
		if ability.Model != constant.DeepSeekSearchModel && ability.Model != constant.DeepSeekFetchModel {
			switch ability.ChannelType {
			case constant.ChannelTypeOpenAI, constant.ChannelTypeAzure,
				constant.ChannelTypeAnthropic, constant.ChannelTypeGemini,
				constant.ChannelTypeDeepSeek:
				endpoints = append(endpoints, constant.EndpointTypeOpenAIResponse)
			case constant.ChannelTypeMoonshot:
				if strings.HasPrefix(ability.Model, "kimi-k3") {
					endpoints = append(endpoints, constant.EndpointTypeOpenAIResponse)
				}
			}
		}
		for _, endpoint := range endpoints {
			value := string(endpoint)
			if !slices.Contains(result[ability.Model], value) {
				result[ability.Model] = append(result[ability.Model], value)
			}
		}
	}
	for name := range result {
		slices.Sort(result[name])
	}
	return result, nil
}

// Route-scoped, non-secret channel facts used to qualify provider task prices.
// Never select a channel key, upstream URL or header override for the catalog.
type ShtabiumRouteChannel struct {
	Model        string
	ChannelID    int
	ChannelType  int
	ModelMapping *string
	Setting      *string
}

func ShtabiumRouteChannels(group string) ([]ShtabiumRouteChannel, error) {
	var sources []ShtabiumRouteChannel
	err := DB.Table("abilities").Select("abilities.model, channels.id AS channel_id, channels.type AS channel_type, channels.model_mapping, channels.setting").Joins("JOIN channels ON channels.id = abilities.channel_id").Where(clause.Eq{Column: clause.Column{Table: "abilities", Name: "group"}, Value: group}).Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).Order("abilities.model, channels.id").Scan(&sources).Error
	return sources, err
}
