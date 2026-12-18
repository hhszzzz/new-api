package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
)

func GetGroups(c *gin.Context) {
	groupNames, err := model.GetGroupNames()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, groupNames)
}

type groupMutationRequest struct {
	OldName     string  `json:"old_name"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Ratio       float64 `json:"ratio"`
	SortOrder   int     `json:"sort_order"`
}

func GetGroupRegistry(c *gin.Context) {
	groups, err := model.ListGroups()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, groups)
}

func GetGroupHistory(c *gin.Context) {
	history, err := model.GroupHistoryNames()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, history)
}

func CreateGroup(c *gin.Context) {
	var request groupMutationRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.CreateGroup(model.Group{
		Name:        request.Name,
		Description: request.Description,
		Ratio:       request.Ratio,
		SortOrder:   request.SortOrder,
	}); err != nil {
		writeGroupMutationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func UpdateGroup(c *gin.Context) {
	var request groupMutationRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiError(c, err)
		return
	}
	group := model.Group{
		Name:        request.Name,
		Description: request.Description,
		Ratio:       request.Ratio,
		SortOrder:   request.SortOrder,
	}
	oldName := strings.TrimSpace(request.OldName)
	var err error
	if oldName != "" && oldName != strings.TrimSpace(request.Name) {
		err = model.RenameGroup(oldName, group)
	} else {
		err = model.UpdateGroup(group)
	}
	if err != nil {
		writeGroupMutationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func DeleteGroup(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		name = c.Query("name")
	}
	if err := model.DeleteGroup(name); err != nil {
		writeGroupMutationError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func writeGroupMutationError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	message := ""
	switch {
	case errors.Is(err, model.ErrGroupNameExists):
		status = http.StatusConflict
		message = model.ErrGroupNameExists.Error()
	case errors.Is(err, model.ErrGroupHasSubscriptions):
		status = http.StatusConflict
		message = model.ErrGroupHasSubscriptions.Error()
	case errors.Is(err, model.ErrGroupNotFound):
		message = model.ErrGroupNotFound.Error()
	case errors.Is(err, model.ErrGroupNameInvalid):
		message = model.ErrGroupNameInvalid.Error()
	case errors.Is(err, model.ErrGroupRemovalRequiresRegistry):
		message = model.ErrGroupRemovalRequiresRegistry.Error()
	case errors.Is(err, model.ErrGroupRatioInvalid):
		message = model.ErrGroupRatioInvalid.Error()
	case errors.Is(err, model.ErrGroupDescriptionTooLong):
		message = model.ErrGroupDescriptionTooLong.Error()
	default:
		common.SysError(common.LogText("group mutation failed: %v", err))
		status = http.StatusInternalServerError
		message = "Update failed"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message))
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]any)
	userId := c.GetInt("id")
	userGroups := []string{"default"}
	primaryGroup := "default"
	if userId > 0 {
		user, err := model.GetUserCache(userId)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		userGroups = user.Groups
		primaryGroup = ""
		if len(user.Groups) > 0 {
			primaryGroup = user.Groups[0]
		}
	}
	usable := service.GetAuthorizedUserGroups(userGroups)
	for groupName, desc := range usable {
		if groupName == "auto" {
			continue
		}
		usableGroups[groupName] = map[string]any{
			"ratio":   service.GetUserGroupRatio(primaryGroup, groupName),
			"desc":    desc,
			"primary": groupName == primaryGroup,
		}
	}
	if _, ok := usable["auto"]; ok {
		usableGroups["auto"] = map[string]any{
			"ratio": "auto",
			"desc":  setting.GetUsableGroupDescription("auto"),
		}
	}
	common.ApiSuccess(c, usableGroups)
}
