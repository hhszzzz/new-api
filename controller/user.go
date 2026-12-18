package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/go-playground/validator/v10"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/account_pool_setting"
	"github.com/QuantumNous/new-api/setting/group_rate_limit_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/resource_modules"

	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// userValidationError explains the first rejected user field in the caller's
// language; the validator's own text is meant for developers.
func userValidationError(err error) error {
	var fieldErrors validator.ValidationErrors
	if errors.As(err, &fieldErrors) && len(fieldErrors) > 0 {
		field := fieldErrors[0]
		switch field.StructField() {
		case "Username":
			return i18n.NewError(i18n.MsgSetupUsernameTooLong, map[string]any{"Max": field.Param()})
		case "Password":
			return i18n.NewError(i18n.MsgUserPasswordLength, map[string]any{"Min": common.MinAccountPasswordLength, "Max": common.MaxAccountPasswordLength})
		case "DisplayName":
			return i18n.NewError(i18n.MsgUserDisplayNameTooLong, map[string]any{"Max": field.Param()})
		case "Email":
			return i18n.NewError(i18n.MsgUserEmailTooLong, map[string]any{"Max": field.Param()})
		}
	}
	return i18n.NewError(i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
}

type LoginRequest struct {
	Username          string `json:"username"`
	Password          string `json:"password"`
	PasswordEncrypted string `json:"password_encrypted"`
	EncryptionKeyID   string `json:"encryption_key_id"`
}

func GetPasswordEncryptionKey(c *gin.Context) {
	if !common.PasswordLoginEncryptionEnabled {
		common.ApiSuccess(c, gin.H{"enabled": false})
		return
	}
	keyID, publicKey := common.PasswordEncryptionPublicKey()
	if keyID == "" || publicKey == "" {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccess(c, gin.H{
		"enabled":    true,
		"kid":        keyID,
		"public_key": publicKey,
	})
}

func requirePasswordLogin(c *gin.Context) bool {
	common.OptionMapRWMutex.RLock()
	enabled := common.PasswordLoginEnabled
	common.OptionMapRWMutex.RUnlock()
	if !enabled {
		common.ApiErrorT(c, "Password login has been disabled by administrator")
	}
	return enabled
}

func Login(c *gin.Context) {
	if !requirePasswordLogin(c) {
		return
	}
	var loginRequest LoginRequest
	err := common.DecodeJson(c.Request.Body, &loginRequest)
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	username := loginRequest.Username
	password := loginRequest.Password
	if common.PasswordLoginEncryptionEnabled {
		if loginRequest.PasswordEncrypted == "" || loginRequest.EncryptionKeyID == "" {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		password, err = common.DecryptPassword(loginRequest.PasswordEncrypted, loginRequest.EncryptionKeyID)
		if err != nil {
			common.ApiErrorT(c, "Username or password is incorrect, or user has been banned")
			return
		}
	}
	if username == "" || password == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	user := model.User{
		Username: username,
		Password: password,
	}
	err = user.ValidateAndFill()
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDatabase):
			common.SysLog(common.LogText("Login database error for user %s: %v", username, err))
			common.ApiErrorT(c, "Database error, please contact the administrator")
		case errors.Is(err, model.ErrUserEmptyCredentials):
			common.ApiErrorT(c, "Invalid parameters")
		default:
			common.ApiErrorT(c, "Username or password is incorrect, or user has been banned")
		}
		return
	}

	setupLogin(&user, nil, c)
}

// loginMethodFromContext 根据请求路径推导登录方式，用于登录审计日志。
func loginMethodFromContext(c *gin.Context) string {
	if method := c.GetString("login_method"); method != "" {
		return method
	}
	switch c.FullPath() {
	case "/api/user/login":
		return "password"
	case "/api/user/login/2fa":
		return "2fa"
	case "/api/user/passkey/login/finish":
		return "passkey"
	case "/api/oauth/wechat":
		return "wechat"
	case "/api/oauth/telegram/login":
		return "telegram"
	case "/api/oauth/:provider":
		if provider := c.Param("provider"); provider != "" {
			return "oauth:" + provider
		}
		return "oauth"
	default:
		return "unknown"
	}
}

// recordLoginAudit 记录登录成功审计日志（对所有用户启用，仅记录成功，不记录失败）。
func recordLoginAudit(user *model.User, c *gin.Context) {
	method := loginMethodFromContext(c)
	ip := c.ClientIP()
	extra := model.AuditOther{
		LoginMethod: method,
		UserAgent:   c.Request.UserAgent(),
	}
	content := fmt.Sprintf("Logged in successfully via %s", method)
	params := map[string]any{
		"method": method,
	}
	if verifiedMethod := c.GetString("login_verification_method"); verifiedMethod != "" {
		params["verification_method"] = verifiedMethod
	}
	model.RecordLoginLog(user.Id, user.Role, user.Username, content, ip, "login", params, extra, c)
}

// setupLogin evaluates the shared login policy after primary authentication.
// Only a completed Passkey ceremony may go directly to session issuance. A
// pending legacy GitHub binding rewrite travels inside the challenge and is
// written only when the verification completes.
func setupLogin(user *model.User, migration *service.LegacyGitHubMigration, c *gin.Context) {
	challenge, err := service.StartLoginVerification(user, loginMethodFromContext(c), migration)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if challenge != nil {
		setAuthNoStore(c)
		common.ApiSuccess(c, challenge)
		return
	}
	setupLoginAtAuthVersion(user, user.AuthVersion, c)
}

func setupLoginAtAuthVersion(user *model.User, expectedAuthVersion int64, c *gin.Context) {
	if user == nil || user.Id <= 0 || user.Status != common.UserStatusEnabled {
		common.ApiErrorT(c, "User has been banned")
		return
	}
	currentUser, err := model.GetSelfUserById(user.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var bundle *service.AuthBundle
	if expectedAuthVersion > 0 {
		bundle, err = service.CreateLoginSessionAtAuthVersion(
			user.Id,
			expectedAuthVersion,
			loginMethodFromContext(c),
			c.ClientIP(),
			c.Request.UserAgent(),
		)
	} else {
		bundle, err = service.CreateLoginSession(
			user.Id,
			loginMethodFromContext(c),
			c.ClientIP(),
			c.Request.UserAgent(),
		)
	}
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	writeLoginResponse(c, currentUser, bundle)
}

func writeLoginResponse(c *gin.Context, user *model.User, bundle *service.AuthBundle) {
	c.Set("login_method", bundle.Session.LoginMethod)
	model.UpdateUserLastLoginAt(user.Id)
	service.WriteRefreshCookie(c, bundle.RefreshToken)
	setAuthNoStore(c)
	recordLoginAudit(user, c)
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
		"data": gin.H{
			"access_token":      bundle.AccessToken,
			"token_type":        bundle.TokenType,
			"access_expires_at": bundle.AccessExpiresAt,
			"session":           bundle.Session,
			"user":              buildSelfUserData(user),
		},
	})
}

// Read the registration and email requirements together so a settings change
// cannot make a single request skip verification and still bind an email.
func passwordRegistrationPolicy() (requireEmail bool, err error) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	if !common.RegisterEnabled {
		return false, common.NewMessage("New user registration has been disabled by administrator")
	}
	if !common.PasswordRegisterEnabled {
		return false, common.NewMessage("Password registration has been disabled by administrator, please use third-party account verification")
	}
	return common.EmailVerificationEnabled, nil
}

func Register(c *gin.Context) {
	requireEmail, err := passwordRegistrationPolicy()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var request struct {
		model.User
		RegistrationCode string `json:"registration_code"`
	}
	err = common.DecodeJson(c.Request.Body, &request)
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	user := request.User
	registrationCode := strings.TrimSpace(request.RegistrationCode)
	registrationCodesRequired := false
	if rateLimitSettings := group_rate_limit_setting.GetSettingSnapshot(); rateLimitSettings != nil {
		registrationCodesRequired = rateLimitSettings.RegistrationCodeRequired
	}
	user.Username = strings.TrimSpace(user.Username)
	user.Email = model.NormalizeEmail(user.Email)
	if user.Username == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiError(c, userValidationError(err))
		return
	}
	verifiedEmail := ""
	registrationIdentityExists := false
	if requireEmail {
		if user.Email == "" || user.VerificationCode == "" {
			common.ApiErrorT(c, "Email verification is enabled, please enter email address and verification code")
			return
		}
		if !common.VerifyCodeWithKey(user.Email, user.VerificationCode, common.EmailVerificationPurpose) {
			common.ApiErrorT(c, "Verification code is incorrect or has expired")
			return
		}
		if err := model.EnsureEmailAvailable(user.Email, 0); err != nil {
			if errors.Is(err, model.ErrEmailAlreadyTaken) {
				if registrationCodesRequired {
					registrationIdentityExists = true
				} else {
					common.ApiErrorT(c, "Email address is already in use")
					return
				}
			} else if registrationCodesRequired {
				common.SysLog(common.LogText("registration email availability check failed: %v", err))
				common.ApiErrorT(c, "Registration failed, please try again")
				return
			} else {
				common.ApiErrorT(c, "Database error, please contact the administrator")
				return
			}
		}
		verifiedEmail = user.Email
	}
	exist, err := model.CheckUserExistOrDeleted(user.Username, verifiedEmail)
	if err != nil {
		common.SysLog(common.LogText("CheckUserExistOrDeleted error: %v", err))
		if registrationCodesRequired {
			common.ApiErrorT(c, "Registration failed, please try again")
		} else {
			common.ApiErrorT(c, "Database error, please contact the administrator")
		}
		return
	}
	if registrationCodesRequired {
		if len(registrationCode) > maxRegistrationCodeLength {
			common.ApiErrorT(c, "Registration failed, please try again")
			return
		}
		registrationCodeUsable, err := model.IsRegistrationCodeUsable(model.RedemptionCodeDigest(registrationCode))
		if err != nil {
			common.SysLog(common.LogText("registration code validation failed: %v", err))
			common.ApiErrorT(c, "Registration failed, please try again")
			return
		}
		if registrationIdentityExists || exist || !registrationCodeUsable {
			common.ApiErrorT(c, "Registration failed, please try again")
			return
		}
	} else if exist {
		common.ApiErrorT(c, "Username already exists or has been deleted")
		return
	}
	// Allow correcting a taken username, then claim the code atomically before insertion.
	if requireEmail && !common.ConsumeCodeWithKey(verifiedEmail, user.VerificationCode, common.EmailVerificationPurpose) {
		common.ApiErrorT(c, "Verification code is incorrect or has expired")
		return
	}
	affCode := user.AffCode // this code is the inviter's code, not the user's own code
	inviterId, _ := model.GetUserIdByAffCode(affCode)
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		Email:       verifiedEmail,
		DisplayName: user.Username,
		InviterId:   inviterId,
		Role:        common.RoleCommonUser, // 明确设置角色为普通用户
	}
	if registrationCodesRequired {
		err = cleanUser.InsertWithRegistrationCode(model.RedemptionCodeDigest(registrationCode), inviterId)
	} else {
		err = cleanUser.Insert(inviterId)
	}
	if err != nil {
		if registrationCodesRequired {
			common.ApiErrorT(c, "Registration failed, please try again")
			return
		}
		if errors.Is(err, model.ErrEmailAlreadyTaken) {
			common.ApiErrorT(c, "Email address is already in use")
			return
		}
		common.ApiError(c, err)
		return
	}

	// 获取插入后的用户ID
	var insertedUser model.User
	if err := model.DB.Where("username = ?", cleanUser.Username).First(&insertedUser).Error; err != nil {
		common.ApiErrorT(c, "User registration failed or user ID retrieval failed")
		return
	}
	// 生成默认令牌
	if constant.GenerateDefaultToken {
		key, err := common.GenerateKey()
		if err != nil {
			common.ApiErrorT(c, "Failed to generate default token")
			common.SysLog(common.LogText("failed to generate token key: %s", err.Error()))
			return
		}
		// 生成默认令牌
		token := model.Token{
			UserId:             insertedUser.Id, // 使用插入后的用户ID
			Name:               i18n.T(c, i18n.MsgUserDefaultTokenName, map[string]any{"Username": cleanUser.Username}),
			Key:                key,
			CreatedTime:        common.GetTimestamp(),
			AccessedTime:       common.GetTimestamp(),
			ExpiredTime:        -1,     // 永不过期
			RemainQuota:        500000, // 示例额度
			UnlimitedQuota:     true,
			ModelLimitsEnabled: false,
			Group:              "default",
		}
		token.AllowUserQuotaQuery = true
		if setting.DefaultUseAutoGroup {
			token.Group = "auto"
			if err := token.SetAutoGroups(service.GetUserAutoGroups(cleanUser.Groups)); err != nil {
				common.ApiErrorT(c, "Failed to configure Auto groups for the default token")
				return
			}
		} else if len(cleanUser.Groups) > 0 {
			token.Group = cleanUser.Groups[0]
		}
		if err := token.Insert(); err != nil {
			common.ApiErrorT(c, "Failed to create default token")
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func GetAllUsers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	sortOptions := model.NewUserSortOptions(c.Query("sort_by"), c.Query("sort_order"))
	users, total, err := model.GetAllUsers(pageInfo, sortOptions)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)

	common.ApiSuccess(c, pageInfo)
	return
}

func SearchUsers(c *gin.Context) {
	keyword := c.Query("keyword")
	group := c.Query("group")
	var role *int
	if roleStr := c.Query("role"); roleStr != "" {
		if parsed, err := strconv.Atoi(roleStr); err == nil {
			role = &parsed
		}
	}
	var status *int
	if statusStr := c.Query("status"); statusStr != "" {
		if parsed, err := strconv.Atoi(statusStr); err == nil {
			status = &parsed
		}
	}
	pageInfo := common.GetPageQuery(c)
	sortOptions := model.NewUserSortOptions(c.Query("sort_by"), c.Query("sort_order"))
	users, total, err := model.SearchUsers(keyword, group, role, status, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), sortOptions)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)
	common.ApiSuccess(c, pageInfo)
	return
}

func canManageTargetRole(myRole int, targetRole int) bool {
	return myRole == common.RoleRootUser || myRole > targetRole
}

func GetUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if !canManageTargetRole(myRole, user.Role) {
		common.ApiErrorT(c, "No permission to access users of same or higher level")
		return
	}
	user.AdminPermissions = authz.Capabilities(user.Id, user.Role)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user,
	})
	return
}

type TransferAffQuotaRequest struct {
	Quota int `json:"quota" binding:"required"`
}

func TransferAffQuota(c *gin.Context) {
	if !requirePaymentCompliance(c) {
		return
	}

	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	tran := TransferAffQuotaRequest{}
	if err := c.ShouldBindJSON(&tran); err != nil {
		common.ApiError(c, err)
		return
	}
	err = user.TransferAffQuotaToQuota(tran.Quota)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserTransferFailed, map[string]any{"Error": common.ErrorMessage(c, err)})
		return
	}
	if err != nil {
		common.ApiErrorT(c, "Transfer failed {{error}}", map[string]any{"error": err.Error()})
		return
	}
	common.ApiSuccessT(c, "Transfer successful", nil)
}

func GetAffCode(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if user.AffCode == "" {
		user.AffCode = common.GetRandomString(4)
		if err := user.Update(false); err != nil {
			common.SysError("failed to save generated aff code for user " + strconv.Itoa(user.Id) + ": " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AffCode,
	})
	return
}

func GetSelf(c *gin.Context) {
	id := c.GetInt("id")
	userRole := c.GetInt("role")
	user, err := model.GetSelfUserById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	responseData := buildSelfUserData(user)
	// The authenticated role is loaded from GetUserCache. It should equal the
	// row role, but use it for capabilities so GetSelf and login/refresh remain
	// consistent with the authorization decision made for this request.
	permissions := calculateUserPermissions(userRole, user.Groups)
	permissions["admin_permissions"] = authz.Capabilities(id, userRole)
	responseData["permissions"] = permissions

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responseData,
	})
	return
}

// buildSelfUserData is the single safe dashboard-user DTO used by GetSelf,
// login and refresh. It intentionally excludes password, management PAT and
// administrator-only remarks.
func buildSelfUserData(user *model.User) map[string]any {
	userSetting := user.GetSetting()
	permissions := calculateUserPermissions(user.Role, user.Groups)
	permissions["admin_permissions"] = authz.Capabilities(user.Id, user.Role)
	return map[string]any{
		"id":                      user.Id,
		"username":                user.Username,
		"display_name":            user.DisplayName,
		"role":                    user.Role,
		"status":                  user.Status,
		"email":                   user.Email,
		"github_id":               user.GitHubId,
		"discord_id":              user.DiscordId,
		"oidc_id":                 user.OidcId,
		"wechat_id":               user.WeChatId,
		"telegram_id":             user.TelegramId,
		"group":                   user.Group,
		"groups":                  user.Groups,
		"topup_group":             user.TopupGroup,
		"model_limits_enabled":    user.ModelLimitsEnabled,
		"model_limits":            user.ModelLimits,
		"model_blocklist_enabled": user.ModelBlocklistEnabled,
		"model_blocklist":         user.ModelBlocklist,
		"quota":                   user.Quota,
		"used_quota":              user.UsedQuota,
		"request_count":           user.RequestCount,
		"aff_code":                user.AffCode,
		"aff_count":               user.AffCount,
		"aff_quota":               user.AffQuota,
		"aff_history_quota":       user.AffHistoryQuota,
		"inviter_id":              user.InviterId,
		"linux_do_id":             user.LinuxDOId,
		"setting":                 user.Setting,
		"stripe_customer":         user.StripeCustomer,
		"sidebar_modules":         userSetting.SidebarModules, // 正确提取sidebar_modules字段
		"permissions":             permissions,
		"has_password":            user.HasPassword,
	}
}

// 计算用户权限的辅助函数
func calculateUserPermissions(userRole int, userGroups []string) map[string]any {
	permissions := map[string]any{}
	resources := resource_modules.EvaluateAll(userRole, userGroups)
	permissions["resources"] = resources
	permissions["account_pool"] = resources[account_pool_setting.ConfigName].Enabled

	// 根据用户角色计算权限
	if userRole == common.RoleRootUser {
		// 超级管理员不需要边栏设置功能
		permissions["sidebar_settings"] = false
		permissions["sidebar_modules"] = map[string]any{}
	} else if userRole == common.RoleAdminUser {
		// 管理员可以设置边栏，但不包含系统设置功能
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]any{
			"admin": map[string]any{
				"setting": false, // 管理员不能访问系统设置
			},
		}
	} else {
		// 普通用户只能设置个人功能，不包含管理员区域
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]any{
			"admin": false, // 普通用户不能访问管理员区域
		}
	}

	return permissions
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfig(userRole int) string {
	defaultConfig := map[string]any{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]any{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]any{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]any{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 资源区域 - 由已注册的资源模块动态生成
	defaultConfig["resources"] = resource_modules.DefaultSidebarConfig()

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]any{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]any{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog(common.LogText("failed to generate the default sidebar config: %s", err.Error()))
		return ""
	}

	return string(configBytes)
}

func GetUserModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		id = c.GetInt("id")
	}
	user, err := model.GetUserCache(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	groups := service.GetAuthorizedUserGroups(user.Groups)
	group := c.Query("group")
	var groupsToQuery []string
	switch {
	case group == "":
		// Start with the administrator-defined membership order, then include
		// every additional group granted by the usable-group rules. Maps do not
		// provide stable iteration order, so the remaining names are sorted.
		seenGroups := make(map[string]struct{}, len(groups))
		for _, userGroup := range user.Groups {
			if _, ok := groups[userGroup]; ok {
				groupsToQuery = append(groupsToQuery, userGroup)
				seenGroups[userGroup] = struct{}{}
			}
		}
		for _, autoGroup := range service.GetUserAutoGroups(user.Groups) {
			if _, ok := groups[autoGroup]; ok {
				if _, seen := seenGroups[autoGroup]; !seen {
					groupsToQuery = append(groupsToQuery, autoGroup)
					seenGroups[autoGroup] = struct{}{}
				}
			}
		}
		remainingGroups := make([]string, 0, len(groups)-len(groupsToQuery))
		for authorizedGroup := range groups {
			if _, seen := seenGroups[authorizedGroup]; !seen {
				remainingGroups = append(remainingGroups, authorizedGroup)
			}
		}
		sort.Strings(remainingGroups)
		groupsToQuery = append(groupsToQuery, remainingGroups...)
	case group == "auto":
		if _, ok := groups[group]; ok {
			groupsToQuery = service.GetUserAutoGroups(user.Groups)
		}
	default:
		if _, ok := groups[group]; ok {
			groupsToQuery = []string{group}
		}
	}
	var models []string
	if client := strings.TrimSpace(c.Query("client")); client != "" {
		models = service.GetGroupsEnabledModelsForClient(groupsToQuery, client, func(group, modelName string, channel *model.Channel) bool {
			return middleware.RequestPluginChannelAllowsClient(c, channel, group, modelName, client)
		})
	} else {
		models = service.GetGroupsEnabledModels(groupsToQuery)
	}
	if user.Role != common.RoleRootUser {
		routeSources, routeErr := model.GetEnabledUserModelRouteSources(user.Id, groupsToQuery)
		if routeErr == nil && len(routeSources) > 0 {
			seen := make(map[string]struct{}, len(models)+len(routeSources))
			for _, modelName := range models {
				seen[modelName] = struct{}{}
			}
			for _, modelName := range routeSources {
				if _, exists := seen[modelName]; !exists {
					models = append(models, modelName)
					seen[modelName] = struct{}{}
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
		filtered := make([]string, 0, len(models))
		for _, modelName := range models {
			matchName := ratio_setting.FormatMatchingModelName(modelName)
			if _, ok := allowed[modelName]; ok {
				filtered = append(filtered, modelName)
			} else if _, ok := allowed[matchName]; ok {
				filtered = append(filtered, modelName)
			}
		}
		models = filtered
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
		filtered := make([]string, 0, len(models))
		for _, modelName := range models {
			matchName := ratio_setting.FormatMatchingModelName(modelName)
			if _, denied := blocked[modelName]; denied {
				continue
			}
			if _, denied := blocked[matchName]; denied {
				continue
			}
			filtered = append(filtered, modelName)
		}
		models = filtered
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    models,
	})
}

func GetUserPolicy(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !canManageTargetRole(c.GetInt("role"), user.Role) {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	common.ApiSuccess(c, model.UserPolicyUpdate{
		Groups:                user.Groups,
		PrimaryGroup:          user.Group,
		TopupGroup:            user.TopupGroup,
		ModelLimitsEnabled:    user.ModelLimitsEnabled,
		ModelLimits:           user.ModelLimits,
		ModelBlocklistEnabled: user.ModelBlocklistEnabled,
		ModelBlocklist:        user.ModelBlocklist,
		CheckinEnabled:        user.CheckinEnabled,
		CheckinMinQuota:       user.CheckinMinQuota,
		CheckinMaxQuota:       user.CheckinMaxQuota,
		QuotaCap:              user.QuotaCap,
		RpmLimit:              user.RpmLimit,
		ConcurrencyLimit:      user.ConcurrencyLimit,
		StreamTpsLimit:        user.StreamTpsLimit,
		FirstTokenDelayMs:     user.FirstTokenDelayMs,
	})
}

func decodeManagedUserMutation(c *gin.Context) (model.User, map[string]json.RawMessage, error) {
	var raw map[string]json.RawMessage
	if err := common.DecodeJson(c.Request.Body, &raw); err != nil {
		return model.User{}, nil, err
	}
	payload, err := common.Marshal(raw)
	if err != nil {
		return model.User{}, nil, err
	}
	var user model.User
	if err := common.Unmarshal(payload, &user); err != nil {
		return model.User{}, nil, err
	}
	return user, raw, nil
}

func userPolicyFromMutation(user model.User, raw map[string]json.RawMessage, fallback *model.UserPolicyUpdate) (*model.UserPolicyUpdate, error) {
	_, hasGroups := raw["groups"]
	_, hasPrimaryGroup := raw["primary_group"]
	_, hasLegacyGroup := raw["group"]
	_, hasTopupGroup := raw["topup_group"]
	_, hasModelLimitsEnabled := raw["model_limits_enabled"]
	_, hasModelLimits := raw["model_limits"]
	_, hasModelBlocklistEnabled := raw["model_blocklist_enabled"]
	_, hasModelBlocklist := raw["model_blocklist"]
	_, hasCheckinEnabled := raw["checkin_enabled"]
	_, hasCheckinMinQuota := raw["checkin_min_quota"]
	_, hasCheckinMaxQuota := raw["checkin_max_quota"]
	_, hasQuotaCap := raw["quota_cap"]
	_, hasRpmLimit := raw["rpm_limit"]
	_, hasConcurrencyLimit := raw["concurrency_limit"]
	_, hasStreamTpsLimit := raw["stream_tps_limit"]
	_, hasFirstTokenDelayMs := raw["first_token_delay_ms"]
	if !hasGroups && !hasPrimaryGroup && !hasLegacyGroup && !hasTopupGroup && !hasModelLimitsEnabled && !hasModelLimits && !hasModelBlocklistEnabled && !hasModelBlocklist &&
		!hasCheckinEnabled && !hasCheckinMinQuota && !hasCheckinMaxQuota && !hasQuotaCap && !hasRpmLimit && !hasConcurrencyLimit && !hasStreamTpsLimit && !hasFirstTokenDelayMs {
		return nil, nil
	}

	update := model.UserPolicyUpdate{
		Groups:                append([]string(nil), user.Groups...),
		PrimaryGroup:          user.Group,
		TopupGroup:            user.TopupGroup,
		ModelLimitsEnabled:    user.ModelLimitsEnabled,
		ModelLimits:           append([]string(nil), user.ModelLimits...),
		ModelBlocklistEnabled: user.ModelBlocklistEnabled,
		ModelBlocklist:        append([]string(nil), user.ModelBlocklist...),
		CheckinEnabled:        user.CheckinEnabled,
		CheckinMinQuota:       user.CheckinMinQuota,
		CheckinMaxQuota:       user.CheckinMaxQuota,
		QuotaCap:              user.QuotaCap,
		RpmLimit:              user.RpmLimit,
		ConcurrencyLimit:      user.ConcurrencyLimit,
		StreamTpsLimit:        user.StreamTpsLimit,
		FirstTokenDelayMs:     user.FirstTokenDelayMs,
	}
	if hasRpmLimit {
		if err := common.Unmarshal(raw["rpm_limit"], &update.RpmLimit); err != nil {
			return nil, err
		}
	}
	if hasConcurrencyLimit {
		if err := common.Unmarshal(raw["concurrency_limit"], &update.ConcurrencyLimit); err != nil {
			return nil, err
		}
	}
	if hasStreamTpsLimit {
		if err := common.Unmarshal(raw["stream_tps_limit"], &update.StreamTpsLimit); err != nil {
			return nil, err
		}
	}
	if hasFirstTokenDelayMs {
		if err := common.Unmarshal(raw["first_token_delay_ms"], &update.FirstTokenDelayMs); err != nil {
			return nil, err
		}
	}
	if !hasGroups {
		switch {
		case hasLegacyGroup:
			var group string
			if err := common.Unmarshal(raw["group"], &group); err != nil {
				return nil, err
			}
			update.Groups = []string{group}
		case fallback != nil:
			update.Groups = append([]string(nil), fallback.Groups...)
		default:
			group := strings.TrimSpace(user.Group)
			if group == "" || group == "auto" {
				registeredGroups, err := model.GetGroupNames()
				if err != nil {
					return nil, err
				}
				if len(registeredGroups) == 0 {
					return nil, common.NewMessage("No user groups are configured for new accounts")
				}
				group = registeredGroups[0]
			}
			update.Groups = []string{group}
		}
	}
	for index := range update.Groups {
		update.Groups[index] = strings.TrimSpace(update.Groups[index])
	}
	if hasPrimaryGroup {
		if err := common.Unmarshal(raw["primary_group"], &update.PrimaryGroup); err != nil {
			return nil, err
		}
	} else if hasGroups && hasLegacyGroup {
		// New clients may keep sending the legacy `group` field alongside the
		// multi-group list. In that shape it identifies the explicit primary
		// group; when it is the only policy field it remains the old single-group
		// replacement handled above.
		if err := common.Unmarshal(raw["group"], &update.PrimaryGroup); err != nil {
			return nil, err
		}
	} else if hasLegacyGroup {
		// A legacy single-group update replaces both the primary membership and
		// its implicit top-up group when the former choices are no longer valid.
		if err := common.Unmarshal(raw["group"], &update.PrimaryGroup); err != nil {
			return nil, err
		}
	} else if !hasPrimaryGroup && fallback != nil {
		update.PrimaryGroup = fallback.PrimaryGroup
		if !service.UserHasGroup(update.Groups, update.PrimaryGroup) {
			update.PrimaryGroup = ""
		}
	}
	if !hasTopupGroup && fallback != nil {
		update.TopupGroup = fallback.TopupGroup
		if !service.UserHasGroup(update.Groups, update.TopupGroup) {
			update.TopupGroup = ""
		}
	}
	if !hasModelLimitsEnabled && fallback != nil {
		update.ModelLimitsEnabled = fallback.ModelLimitsEnabled
	}
	if !hasModelLimits && fallback != nil {
		update.ModelLimits = append([]string(nil), fallback.ModelLimits...)
	}
	if !hasModelBlocklistEnabled && fallback != nil {
		update.ModelBlocklistEnabled = fallback.ModelBlocklistEnabled
	}
	if !hasModelBlocklist && fallback != nil {
		update.ModelBlocklist = append([]string(nil), fallback.ModelBlocklist...)
	}
	if !hasCheckinEnabled && fallback != nil {
		update.CheckinEnabled = fallback.CheckinEnabled
	}
	if !hasCheckinMinQuota && fallback != nil {
		update.CheckinMinQuota = fallback.CheckinMinQuota
	}
	if !hasCheckinMaxQuota && fallback != nil {
		update.CheckinMaxQuota = fallback.CheckinMaxQuota
	}
	if !hasQuotaCap && fallback != nil {
		update.QuotaCap = fallback.QuotaCap
	}
	if !hasRpmLimit && fallback != nil {
		update.RpmLimit = fallback.RpmLimit
	}
	if !hasConcurrencyLimit && fallback != nil {
		update.ConcurrencyLimit = fallback.ConcurrencyLimit
	}
	if !hasStreamTpsLimit && fallback != nil {
		update.StreamTpsLimit = fallback.StreamTpsLimit
	}
	if !hasFirstTokenDelayMs && fallback != nil {
		update.FirstTokenDelayMs = fallback.FirstTokenDelayMs
	}

	allowUnassigned := fallback != nil && len(fallback.Groups) == 0 && strings.TrimSpace(user.Group) == ""
	normalized, err := normalizeUserPolicyUpdate(update, allowUnassigned)
	if err != nil {
		return nil, err
	}
	return &normalized, nil
}

func normalizeUserPolicyUpdate(update model.UserPolicyUpdate, allowUnassigned bool) (model.UserPolicyUpdate, error) {
	seenGroups := make(map[string]struct{}, len(update.Groups))
	groups := make([]string, 0, len(update.Groups))
	for _, group := range update.Groups {
		group = strings.TrimSpace(group)
		if group == "" || group == "auto" || !ratio_setting.ContainsGroupRatio(group) {
			return model.UserPolicyUpdate{}, common.NewMessage("Invalid user group: {{group}}", map[string]any{"group": group})
		}
		if _, exists := seenGroups[group]; exists {
			continue
		}
		seenGroups[group] = struct{}{}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		if !allowUnassigned {
			return model.UserPolicyUpdate{}, common.NewMessage("Select at least one user group")
		}
		update.Groups = []string{}
		update.PrimaryGroup = ""
		update.TopupGroup = ""
	} else {
		update.PrimaryGroup = strings.TrimSpace(update.PrimaryGroup)
		if update.PrimaryGroup == "" {
			update.PrimaryGroup = groups[0]
		}
		if !service.UserHasGroup(groups, update.PrimaryGroup) {
			return model.UserPolicyUpdate{}, common.NewMessage("The default group must be one of the selected groups")
		}
		// Keep the primary membership first so legacy reads of users.group and
		// older token fallback behavior remain deterministic.
		orderedGroups := make([]string, 0, len(groups))
		orderedGroups = append(orderedGroups, update.PrimaryGroup)
		for _, group := range groups {
			if group != update.PrimaryGroup {
				orderedGroups = append(orderedGroups, group)
			}
		}
		update.Groups = orderedGroups
		update.TopupGroup = strings.TrimSpace(update.TopupGroup)
		if update.TopupGroup == "" {
			update.TopupGroup = update.PrimaryGroup
		}
		if !ratio_setting.ContainsGroupRatio(update.TopupGroup) || !service.UserHasGroup(groups, update.TopupGroup) {
			// Older clients still send a stored top-up group even though the
			// current editor derives it from the primary group. If the user
			// removes that old membership, fall back to the valid primary group.
			update.TopupGroup = update.PrimaryGroup
		}
	}

	publicModels := make(map[string]struct{})
	for _, pricing := range model.GetPricing() {
		publicModels[pricing.ModelName] = struct{}{}
	}
	models, err := normalizeUserPolicyModels(update.ModelLimits, publicModels)
	if err != nil {
		return model.UserPolicyUpdate{}, err
	}
	blockedModels, err := normalizeUserPolicyModels(update.ModelBlocklist, publicModels)
	if err != nil {
		return model.UserPolicyUpdate{}, err
	}
	update.ModelLimits = models
	update.ModelBlocklist = blockedModels
	if err := validateUserCheckinOverride(update.CheckinMinQuota, update.CheckinMaxQuota); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	if err := validateUserQuotaCap(update.QuotaCap); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	if err := validateUserRateLimit(i18n.MsgUserLimitNameRPM, update.RpmLimit); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	if err := validateUserRateLimit(i18n.MsgUserLimitNameConcurrency, update.ConcurrencyLimit); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	if err := validateUserRateLimit(i18n.MsgUserLimitNameStreamTPS, update.StreamTpsLimit); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	if err := validateUserRateLimit(i18n.MsgUserLimitNameFirstTokenDelay, update.FirstTokenDelayMs); err != nil {
		return model.UserPolicyUpdate{}, err
	}
	return update, nil
}

// maxUserCheckinQuotaOverride bounds admin-set per-user check-in rewards so a
// typo cannot approach the 32-bit quota columns.
const maxUserCheckinQuotaOverride = 1_000_000_000

// maxUserQuotaCap keeps the balance cap inside the 32-bit quota column range.
const maxUserQuotaCap = 2_000_000_000

const maxUserRateLimit = 2_147_483_647

func validateUserRateLimit(name i18n.Key, limit *int) error {
	if limit == nil {
		return nil
	}
	if *limit < 1 || *limit > maxUserRateLimit {
		return i18n.NewError(i18n.MsgUserRateLimitRange, map[string]any{"Name": name, "Max": maxUserRateLimit})
	}
	return nil
}

func userRateLimitAudit(raw map[string]json.RawMessage, update *model.UserPolicyUpdate) map[string]any {
	if update == nil {
		return nil
	}
	entries := make(map[string]any)
	add := func(key string, value *int) {
		if _, exists := raw[key]; !exists {
			return
		}
		entry := map[string]any{"mode": "clear"}
		if value != nil {
			entry["mode"] = "custom"
			entry["value"] = *value
		}
		entries[key] = entry
	}
	add("rpm_limit", update.RpmLimit)
	add("concurrency_limit", update.ConcurrencyLimit)
	add("stream_tps_limit", update.StreamTpsLimit)
	add("first_token_delay_ms", update.FirstTokenDelayMs)
	if len(entries) == 0 {
		return nil
	}
	return entries
}

func validateUserQuotaCap(cap *int) error {
	if cap == nil {
		return nil
	}
	if *cap < 0 {
		return i18n.NewError(i18n.MsgUserQuotaCapNegative, nil)
	}
	if *cap > maxUserQuotaCap {
		return i18n.NewError(i18n.MsgUserQuotaCapTooLarge, map[string]any{"Max": maxUserQuotaCap})
	}
	return nil
}

func validateUserCheckinOverride(minQuota, maxQuota *int) error {
	if (minQuota == nil) != (maxQuota == nil) {
		return i18n.NewError(i18n.MsgUserCheckinQuotaPairRequired, nil)
	}
	if minQuota == nil {
		return nil
	}
	if *minQuota < 0 || *maxQuota < 0 {
		return i18n.NewError(i18n.MsgUserCheckinQuotaNegative, nil)
	}
	if *maxQuota < *minQuota {
		return i18n.NewError(i18n.MsgUserCheckinQuotaMaxBelowMin, nil)
	}
	if *maxQuota > maxUserCheckinQuotaOverride {
		return i18n.NewError(i18n.MsgUserCheckinQuotaTooLarge, map[string]any{"Max": maxUserCheckinQuotaOverride})
	}
	return nil
}

func normalizeUserPolicyModels(models []string, publicModels map[string]struct{}) ([]string, error) {
	seenModels := make(map[string]struct{}, len(models))
	normalized := make([]string, 0, len(models))
	for _, modelName := range models {
		modelName = strings.TrimSpace(modelName)
		if _, exists := publicModels[modelName]; !exists {
			return nil, i18n.NewError(i18n.MsgUserModelNotPublic, map[string]any{"Model": modelName})
		}
		if _, exists := seenModels[modelName]; exists {
			continue
		}
		seenModels[modelName] = struct{}{}
		normalized = append(normalized, modelName)
	}
	return normalized, nil
}

func UpdateUserPolicy(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !canManageTargetRole(c.GetInt("role"), user.Role) {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	var raw map[string]json.RawMessage
	if err := common.DecodeJson(c.Request.Body, &raw); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	payload, err := common.Marshal(raw)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var update model.UserPolicyUpdate
	if err := common.Unmarshal(payload, &update); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if _, exists := raw["model_blocklist_enabled"]; !exists {
		update.ModelBlocklistEnabled = user.ModelBlocklistEnabled
	}
	if _, exists := raw["model_blocklist"]; !exists {
		update.ModelBlocklist = append([]string(nil), user.ModelBlocklist...)
	}
	if _, exists := raw["checkin_enabled"]; !exists {
		update.CheckinEnabled = user.CheckinEnabled
	}
	if _, exists := raw["checkin_min_quota"]; !exists {
		update.CheckinMinQuota = user.CheckinMinQuota
	}
	if _, exists := raw["checkin_max_quota"]; !exists {
		update.CheckinMaxQuota = user.CheckinMaxQuota
	}
	if _, exists := raw["quota_cap"]; !exists {
		update.QuotaCap = user.QuotaCap
	}
	if _, exists := raw["rpm_limit"]; !exists {
		update.RpmLimit = user.RpmLimit
	}
	if _, exists := raw["concurrency_limit"]; !exists {
		update.ConcurrencyLimit = user.ConcurrencyLimit
	}
	if _, exists := raw["stream_tps_limit"]; !exists {
		update.StreamTpsLimit = user.StreamTpsLimit
	}
	if _, exists := raw["first_token_delay_ms"]; !exists {
		update.FirstTokenDelayMs = user.FirstTokenDelayMs
	}
	update, err = normalizeUserPolicyUpdate(update, len(user.Groups) == 0 && strings.TrimSpace(user.Group) == "")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.ReplaceUserPolicy(id, update); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, id, "user.policy.update", map[string]any{
		"groups":                  update.Groups,
		"primary_group":           update.PrimaryGroup,
		"topup_group":             update.TopupGroup,
		"model_limits_enabled":    update.ModelLimitsEnabled,
		"model_limit_count":       len(update.ModelLimits),
		"model_blocklist_enabled": update.ModelBlocklistEnabled,
		"model_blocklist_count":   len(update.ModelBlocklist),
		"rate_limits":             userRateLimitAudit(raw, &update),
	})
	common.ApiSuccess(c, nil)
}

func UpdateUser(c *gin.Context) {
	updatedUser, rawMutation, err := decodeManagedUserMutation(c)
	if err != nil || updatedUser.Id == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updatedUser.Username = strings.TrimSpace(updatedUser.Username)
	if updatedUser.Username == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := common.Validate.StructExcept(&updatedUser, "Password"); err != nil {
		common.ApiError(c, userValidationError(err))
		return
	}
	originUser, err := model.GetUserById(updatedUser.Id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if updatedUser.Role != common.RoleGuestUser && updatedUser.Role != originUser.Role {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updatedUser.Role = originUser.Role
	myRole := c.GetInt("role")
	if !canManageTargetRole(myRole, originUser.Role) {
		common.ApiErrorT(c, "No permission to update users of same or higher permission level")
		return
	}
	originPolicy := model.UserPolicyUpdate{
		Groups:                append([]string(nil), originUser.Groups...),
		PrimaryGroup:          originUser.Group,
		TopupGroup:            originUser.TopupGroup,
		ModelLimitsEnabled:    originUser.ModelLimitsEnabled,
		ModelLimits:           append([]string(nil), originUser.ModelLimits...),
		ModelBlocklistEnabled: originUser.ModelBlocklistEnabled,
		ModelBlocklist:        append([]string(nil), originUser.ModelBlocklist...),
		CheckinEnabled:        originUser.CheckinEnabled,
		CheckinMinQuota:       originUser.CheckinMinQuota,
		CheckinMaxQuota:       originUser.CheckinMaxQuota,
		QuotaCap:              originUser.QuotaCap,
		RpmLimit:              originUser.RpmLimit,
		ConcurrencyLimit:      originUser.ConcurrencyLimit,
		StreamTpsLimit:        originUser.StreamTpsLimit,
		FirstTokenDelayMs:     originUser.FirstTokenDelayMs,
	}
	policyUpdate, err := userPolicyFromMutation(updatedUser, rawMutation, &originPolicy)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// The membership table is authoritative. Keep EditWithTx from writing a
	// legacy group value that could diverge from the policy transaction below.
	updatedUser.Group = originUser.Group
	if updatedUser.Password == "$I_LOVE_U" {
		updatedUser.Password = "" // rollback to what it should be
	}
	updatePassword := updatedUser.Password != ""
	auditParams := map[string]any{
		"username": originUser.Username,
		"id":       updatedUser.Id,
	}
	// Resetting a password or rewriting the admin permission matrix changes what
	// the managed account can do or who can sign in to it.
	if updatePassword || updatedUser.AdminPermissions != nil {
		authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserUpdate, service.AdminUserContext{UserID: updatedUser.Id})
		if authorization == nil {
			return
		}
		auditParams["verification_method"] = authorization.Method
		auditParams["password_reset"] = updatePassword
		auditParams["admin_permissions_updated"] = updatedUser.AdminPermissions != nil
	}
	authzTouched := false
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		if policyUpdate != nil {
			// Match the group -> user -> membership lock order used by group
			// rename/delete before EditWithTx acquires the user row for writing.
			if err := model.LockRegisteredGroupsWithTx(tx, policyUpdate.Groups...); err != nil {
				return err
			}
		}
		if err := updatedUser.EditWithTx(tx, updatePassword); err != nil {
			return err
		}
		if policyUpdate != nil {
			if _, err := model.ReplaceUserPolicyWithTx(tx, updatedUser.Id, *policyUpdate); err != nil {
				return err
			}
		}
		touched, err := updateAdminPermissionsForUserInTx(c, tx, updatedUser.Id, originUser.Role, updatedUser.AdminPermissions)
		authzTouched = touched
		return err
	}); err != nil {
		common.ApiError(c, err)
		return
	}
	if authzTouched {
		model.BumpSyncTopic(model.SyncTopicAuthz)
		if err := authz.ReloadPolicy(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if updatedUser.AuthVersion > originUser.AuthVersion {
		if _, err := model.RevokeAllUserSessions(updatedUser.Id, "admin_user_update"); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if policyUpdate != nil {
		if err := model.PublishUserPolicyCache(updatedUser.Id); err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.InvalidateUserTokensCache(updatedUser.Id); err != nil {
			common.ApiError(c, err)
			return
		}
	} else if err := model.PublishUserAuthCache(updatedUser.Id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, updatedUser.Id, "user.update", map[string]any{
		"username":       originUser.Username,
		"id":             updatedUser.Id,
		"policy_updated": policyUpdate != nil,
		"rate_limits":    userRateLimitAudit(rawMutation, policyUpdate),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func AdminClearUserBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	bindingType := strings.ToLower(strings.TrimSpace(c.Param("binding_type")))
	if bindingType == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	myRole := c.GetInt("role")
	if !canManageTargetRole(myRole, user.Role) {
		common.ApiErrorT(c, "No permission to access users of same or higher level")
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserBindingClear, service.AdminUserBindingContext{UserID: user.Id, BindingType: bindingType})
	if authorization == nil {
		return
	}

	if err := user.ClearBinding(bindingType); err != nil {
		common.ApiError(c, err)
		return
	}

	recordManageAuditFor(c, user.Id, "user.binding_clear", map[string]any{
		"bindingType":         bindingType,
		"username":            user.Username,
		"verification_method": authorization.Method,
	})

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": common.TranslateMessage(c, i18n.MsgOperationSuccess),
	})
}

func UpdateSelf(c *gin.Context) {
	var requestData map[string]any
	if err := common.DecodeJson(c.Request.Body, &requestData); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	passwordRequested := false
	if value, exists := requestData["password"]; exists && value != nil {
		password, isString := value.(string)
		passwordRequested = !isString || password != ""
	}
	succeeded, notificationFailed := false, false
	if passwordRequested {
		defer func() {
			recordUserSecurityAudit(c, c.GetInt("id"), "user.password_change", map[string]any{"success": succeeded, "notification_failed": notificationFailed})
		}()
	}
	// 检查是否是用户设置更新请求 (sidebar_modules 或 language)
	if sidebarModules, sidebarExists := requestData["sidebar_modules"]; sidebarExists && !passwordRequested {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新sidebar_modules字段
		if sidebarModulesStr, ok := sidebarModules.(string); ok {
			currentSetting.SidebarModules = sidebarModulesStr
		}

		if err := model.UpdateUserSetting(user.Id, currentSetting); err != nil {
			common.ApiErrorT(c, "Update failed")
			return
		}

		common.ApiSuccessT(c, "Update successful", nil)
		return
	}

	// 检查是否是语言偏好更新请求
	if language, langExists := requestData["language"]; langExists && !passwordRequested {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新language字段
		if langStr, ok := language.(string); ok {
			currentSetting.Language = langStr
		}

		if err := model.UpdateUserSetting(user.Id, currentSetting); err != nil {
			common.ApiErrorT(c, "Update failed")
			return
		}

		common.ApiSuccessT(c, "Update successful", nil)
		return
	}

	// 原有的用户信息更新逻辑
	var user model.User
	requestDataBytes, err := common.Marshal(requestData)
	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err = common.Unmarshal(requestDataBytes, &user); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	if err := common.Validate.StructExcept(&user, "Password"); err != nil {
		common.ApiErrorT(c, "Invalid input")
		return
	}

	cleanUser := model.User{
		Id:          c.GetInt("id"),
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
	}
	if user.Password != "" {
		identity, ok := middleware.GetStepUpIdentity(c)
		if !ok {
			writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
			return
		}
		current, err := model.GetUserById(identity.UserID, true)
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		firstPassword := current.Password == ""
		scope := service.VerificationScopePasswordChange
		if firstPassword {
			scope = service.VerificationScopePasswordSet
		}
		if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: scope}) == nil {
			return
		}
		cleanUser.OriginalPassword = user.OriginalPassword
		if err := model.ChangeUserPassword(identity, &cleanUser, firstPassword); err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		succeeded = true
		notificationFailed = service.NotifyAccountSecurityChange(service.AccountMailLanguage(c, current.Id), current.Email, i18n.MsgSecurityEventPasswordUpdated) != nil
		if err := model.PublishUserAuthCache(cleanUser.Id); err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		bundle, err := service.AdvanceCurrentSessionToUserVersion(identity, "password_changed")
		if err != nil {
			writeSecurityOperationError(c, err)
			return
		}
		data := authRotationData(bundle)
		data["has_password"] = true
		data["notification_warning"] = notificationFailed
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data":    data,
		})
		return
	}
	if err := cleanUser.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
	return
}

func DeleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	originUser, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role {
		common.ApiErrorT(c, "No permission to update users of same or higher permission level")
		return
	}
	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserDelete, service.AdminUserContext{UserID: originUser.Id})
	if authorization == nil {
		return
	}
	revokedAccessTokens, err := model.HardDeleteUserById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAuditFor(c, originUser.Id, "user.delete", map[string]any{
		"username":              originUser.Username,
		"id":                    originUser.Id,
		"verification_method":   authorization.Method,
		"revoked_access_tokens": revokedAccessTokens,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func DeleteSelf(c *gin.Context) {
	setAuthNoStore(c)
	succeeded := false
	var revokedAccessTokens int64
	defer func() {
		params := map[string]any{"success": succeeded}
		if succeeded {
			params["revoked_access_tokens"] = revokedAccessTokens
		}
		recordUserSecurityAudit(c, c.GetInt("id"), "user.account_delete", params)
	}()
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAccountDelete}) == nil {
		return
	}
	identity, _ := middleware.GetStepUpIdentity(c)
	var err error
	if revokedAccessTokens, err = model.DeleteUserForSession(identity); err != nil {
		if errors.Is(err, model.ErrCannotDeleteRootUser) {
			common.ApiErrorT(c, "Cannot delete super administrator account")
			return
		}
		writeSecurityOperationError(c, err)
		return
	}
	succeeded = true
	service.ClearRefreshCookie(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    gin.H{},
	})
}

func CreateUser(c *gin.Context) {
	user, rawMutation, err := decodeManagedUserMutation(c)
	user.Username = strings.TrimSpace(user.Username)
	if err != nil || user.Username == "" || user.Password == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiError(c, userValidationError(err))
		return
	}
	if user.DisplayName == "" {
		user.DisplayName = user.Username
	}
	if !common.IsValidateRole(user.Role) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	myRole := c.GetInt("role")
	if user.Role >= myRole {
		common.ApiErrorT(c, "Cannot create users with permission level equal to or higher than yourself")
		return
	}
	policyUpdate, err := userPolicyFromMutation(user, rawMutation, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	auditParams := map[string]any{"role": user.Role}
	if user.Role >= common.RoleAdminUser {
		authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserCreate, service.AdminUserCreateContext{Role: user.Role})
		if authorization == nil {
			return
		}
		auditParams["verification_method"] = authorization.Method
	}
	// Even for admin users, we cannot fully trust them!
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
		Role:        user.Role, // 保持管理员设置的角色
		Group:       user.Group,
	}
	if policyUpdate != nil {
		cleanUser.Group = policyUpdate.PrimaryGroup
	}
	authzTouched := false
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := cleanUser.InsertWithTx(tx, 0); err != nil {
			return err
		}
		if policyUpdate != nil {
			if _, err := model.ReplaceUserPolicyWithTx(tx, cleanUser.Id, *policyUpdate); err != nil {
				return err
			}
		}
		touched, err := updateAdminPermissionsForUserInTx(c, tx, cleanUser.Id, cleanUser.Role, user.AdminPermissions)
		authzTouched = touched
		return err
	}); err != nil {
		common.ApiError(c, err)
		return
	}
	if authzTouched {
		model.BumpSyncTopic(model.SyncTopicAuthz)
		if err := authz.ReloadPolicy(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if policyUpdate != nil {
		if err := model.PublishUserPolicyCache(cleanUser.Id); err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.InvalidateUserTokensCache(cleanUser.Id); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	cleanUser.FinishInsert(0)

	auditParams["username"] = cleanUser.Username
	auditParams["policy_updated"] = policyUpdate != nil
	auditParams["rate_limits"] = userRateLimitAudit(rawMutation, policyUpdate)
	recordManageAuditFor(c, cleanUser.Id, "user.create", auditParams)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func updateAdminPermissionsForUserInTx(c *gin.Context, tx *gorm.DB, userID int, userRole int, permissions map[string]map[string]bool) (bool, error) {
	if permissions == nil {
		if userRole < common.RoleAdminUser && c.GetInt("role") == common.RoleRootUser {
			return true, authz.ClearUserAuthorizationInTx(tx, userID)
		}
		return false, nil
	}
	if c.GetInt("role") != common.RoleRootUser {
		return false, errors.New(i18n.T(c, i18n.MsgUserAdminPermissionRootOnly))
	}
	if userRole < common.RoleAdminUser {
		return true, authz.ClearUserAuthorizationInTx(tx, userID)
	}
	return true, authz.SetUserPermissionsInTx(tx, userID, permissions)
}

type ManageRequest struct {
	Id     int    `json:"id"`
	Action string `json:"action"`
	Value  int    `json:"value"`
	Mode   string `json:"mode"`
}

// ManageUser Only admin user can do this
func ManageUser(c *gin.Context) {
	var req ManageRequest
	err := common.DecodeJson(c.Request.Body, &req)

	if err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Action == "add_quota" {
		manageUserQuota(c, req)
		return
	}
	user := model.User{
		Id: req.Id,
	}
	// Fill attributes
	model.DB.Unscoped().Where(&user).First(&user)
	if user.Id == 0 {
		common.ApiErrorT(c, "User does not exist")
		return
	}
	myRole := c.GetInt("role")
	if !canManageTargetRole(myRole, user.Role) {
		common.ApiErrorT(c, "No permission to update users of same or higher permission level")
		return
	}
	switch req.Action {
	case "disable":
		user.Status = common.UserStatusDisabled
		if user.Role == common.RoleRootUser {
			common.ApiErrorT(c, "Cannot disable super administrator user")
			return
		}
	case "enable":
		user.Status = common.UserStatusEnabled
	case "delete":
		if user.Role == common.RoleRootUser {
			common.ApiErrorT(c, "Cannot delete super administrator account")
			return
		}
		authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserDelete, service.AdminUserContext{UserID: user.Id})
		if authorization == nil {
			return
		}
		revokedAccessTokens, err := user.Delete()
		if err != nil {
			common.SysError("failed to delete user " + strconv.Itoa(user.Id) + ": " + err.Error())
			common.ApiErrorI18n(c, i18n.MsgDeleteFailed)
			return
		}
		// 删除用户后，强制清理 Redis 中所有该用户令牌的缓存，
		// 避免已缓存的令牌在 TTL 过期前仍能通过 TokenAuth 校验。
		if err := model.InvalidateUserTokensCache(user.Id); err != nil {
			common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
		}
		recordManageAuditFor(c, user.Id, "user.manage", map[string]any{
			"action":                req.Action,
			"username":              user.Username,
			"id":                    user.Id,
			"verification_method":   authorization.Method,
			"revoked_access_tokens": revokedAccessTokens,
		})
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	case "promote":
		if myRole != common.RoleRootUser {
			common.ApiErrorT(c, "Regular administrators cannot promote other users to administrator")
			return
		}
		if user.Role >= common.RoleAdminUser {
			common.ApiErrorT(c, "This user is already an administrator")
			return
		}
		user.Role = common.RoleAdminUser
	case "demote":
		if user.Role == common.RoleRootUser {
			common.ApiErrorT(c, "Cannot demote super administrator user")
			return
		}
		if user.Role == common.RoleCommonUser {
			common.ApiErrorT(c, "This user is already a common user")
			return
		}
		user.Role = common.RoleCommonUser
	default:
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	authorization := requireAdminUserProof(c, service.VerificationScopeAdminUserManage, service.AdminUserManageContext{UserID: user.Id, Action: req.Action})
	if authorization == nil {
		return
	}
	if req.Action == "demote" {
		if err := model.DB.Transaction(func(tx *gorm.DB) error {
			if err := user.UpdateWithTx(tx, false); err != nil {
				return err
			}
			return authz.ClearUserAuthorizationInTx(tx, user.Id)
		}); err != nil {
			common.ApiError(c, err)
			return
		}
		model.BumpSyncTopic(model.SyncTopicAuthz)
		if err := authz.ReloadPolicy(); err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.PublishUserAuthCache(user.Id); err != nil {
			common.ApiError(c, err)
			return
		}
		if _, err := model.RevokeAllUserSessions(user.Id, "admin_demote"); err != nil {
			common.ApiError(c, err)
			return
		}
	} else {
		if err := user.Update(false); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	// Update/UpdateWithTx has already published the new user hash and revoked
	// browser sessions exactly once. Only PAT/relay token caches still need an
	// explicit invalidation; deleting the user hash here would discard the
	// freshly published auth-version floor.
	if err := model.InvalidateUserTokensCache(user.Id); err != nil {
		common.SysLog(common.LogText("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
	}
	recordManageAuditFor(c, user.Id, "user.manage", map[string]any{
		"action":              req.Action,
		"username":            user.Username,
		"id":                  user.Id,
		"verification_method": authorization.Method,
	})
	clearUser := model.User{
		Role:   user.Role,
		Status: user.Status,
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    clearUser,
	})
	return
}

type topUpRequest struct {
	Key string `json:"key"`
}

var topUpLocks sync.Map
var topUpCreateLock sync.Mutex

type topUpTryLock struct {
	ch chan struct{}
}

func newTopUpTryLock() *topUpTryLock {
	return &topUpTryLock{ch: make(chan struct{}, 1)}
}

func (l *topUpTryLock) TryLock() bool {
	select {
	case l.ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *topUpTryLock) Unlock() {
	select {
	case <-l.ch:
	default:
	}
}

func getTopUpLock(userID int) *topUpTryLock {
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	topUpCreateLock.Lock()
	defer topUpCreateLock.Unlock()
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	l := newTopUpTryLock()
	topUpLocks.Store(userID, l)
	return l
}

func TopUp(c *gin.Context) {
	if !operation_setting.IsPaymentComplianceConfirmed() {
		common.ApiErrorT(c, "Payment, redemption, subscription, and invitation reward features are disabled. The administrator must confirm compliance terms before enabling them.")
		return
	}

	id := c.GetInt("id")
	lock := getTopUpLock(id)
	if !lock.TryLock() {
		common.ApiErrorT(c, "Top-up is processing, please try again later")
		return
	}
	defer lock.Unlock()
	req := topUpRequest{}
	err := c.ShouldBindJSON(&req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := model.RedeemRedemptionCode(req.Key, id)
	if err != nil {
		// The quota cap is the user's own account state, so surfacing it leaks
		// nothing about the redemption code itself (the code stays unused).
		if errors.Is(err, model.ErrQuotaCapExceeded) {
			common.ApiErrorI18n(c, i18n.MsgUserRedeemQuotaCapExceeded)
			return
		}
		// 不向用户暴露兑换失败的细分原因，避免攻击者根据错误类型判断兑换码状态。
		common.ApiErrorT(c, "Redemption failed, please try again later")
		logger.LogError(c, common.LogText("failed to redeem a code for user %d: %s", id, err.Error()))
		return
	}
	var data any = result
	if result.Type == model.RedemptionTypeBalance {
		data = result.Quota
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
}

type UpdateUserSettingRequest struct {
	QuotaWarningType                 string  `json:"notify_type"`
	QuotaWarningThreshold            float64 `json:"quota_warning_threshold"`
	QuotaWarningEnabled              *bool   `json:"quota_warning_enabled,omitempty"`
	WebhookUrl                       string  `json:"webhook_url,omitempty"`
	WebhookSecret                    string  `json:"webhook_secret,omitempty"`
	NotificationEmail                string  `json:"notification_email,omitempty"`
	BarkUrl                          string  `json:"bark_url,omitempty"`
	GotifyUrl                        string  `json:"gotify_url,omitempty"`
	GotifyToken                      string  `json:"gotify_token,omitempty"`
	GotifyPriority                   int     `json:"gotify_priority,omitempty"`
	UpstreamModelUpdateNotifyEnabled *bool   `json:"upstream_model_update_notify_enabled,omitempty"`
	ChannelNotifyEnabled             *bool   `json:"channel_notify_enabled,omitempty"`
	AcceptUnsetModelRatioModel       bool    `json:"accept_unset_model_ratio_model"`
	RecordIpLog                      bool    `json:"record_ip_log"`
	HideFromRankings                 *bool   `json:"hide_from_rankings,omitempty"`
}

func UpdateUserSetting(c *gin.Context) {
	var req UpdateUserSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	// 验证预警类型
	if req.QuotaWarningType != hostdto.NotifyTypeEmail && req.QuotaWarningType != hostdto.NotifyTypeWebhook && req.QuotaWarningType != hostdto.NotifyTypeBark && req.QuotaWarningType != hostdto.NotifyTypeGotify {
		common.ApiErrorI18n(c, i18n.MsgSettingInvalidType)
		return
	}

	// 验证预警阈值，0 表示使用系统默认阈值
	if req.QuotaWarningThreshold < 0 {
		common.ApiErrorT(c, "Reminder threshold cannot be negative")
		return
	}

	// 如果是webhook类型,验证webhook地址
	if req.QuotaWarningType == hostdto.NotifyTypeWebhook {
		if req.WebhookUrl == "" {
			common.ApiErrorT(c, "Webhook URL cannot be empty")
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.WebhookUrl); err != nil {
			common.ApiErrorT(c, "Invalid Webhook URL")
			return
		}
	}

	// 如果是邮件类型，验证邮箱地址
	if req.QuotaWarningType == hostdto.NotifyTypeEmail && req.NotificationEmail != "" {
		// 验证邮箱格式
		if !strings.Contains(req.NotificationEmail, "@") {
			common.ApiErrorT(c, "Invalid email address")
			return
		}
	}

	// 如果是Bark类型，验证Bark URL
	if req.QuotaWarningType == hostdto.NotifyTypeBark {
		if req.BarkUrl == "" {
			common.ApiErrorT(c, "Bark push URL cannot be empty")
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.BarkUrl); err != nil {
			common.ApiErrorT(c, "Invalid Bark push URL")
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.BarkUrl, "https://") && !strings.HasPrefix(req.BarkUrl, "http://") {
			common.ApiErrorT(c, "URL must start with http:// or https://")
			return
		}
	}

	// 如果是Gotify类型，验证Gotify URL和Token
	if req.QuotaWarningType == hostdto.NotifyTypeGotify {
		if req.GotifyUrl == "" {
			common.ApiErrorT(c, "Gotify server URL cannot be empty")
			return
		}
		if req.GotifyToken == "" {
			common.ApiErrorT(c, "Gotify token cannot be empty")
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.GotifyUrl); err != nil {
			common.ApiErrorT(c, "Invalid Gotify server URL")
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.GotifyUrl, "https://") && !strings.HasPrefix(req.GotifyUrl, "http://") {
			common.ApiErrorT(c, "URL must start with http:// or https://")
			return
		}
	}

	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 从已保存的设置出发，语言、侧边栏、扣费策略等不由此表单管理的字段保持不变；
	// 请求未携带的开关也保持原值
	settings := user.GetSetting()
	settings.NotifyType = req.QuotaWarningType
	settings.QuotaWarningThreshold = req.QuotaWarningThreshold
	settings.AcceptUnsetRatioModel = req.AcceptUnsetModelRatioModel
	settings.RecordIpLog = req.RecordIpLog
	if req.QuotaWarningEnabled != nil {
		settings.QuotaWarningEnabled = req.QuotaWarningEnabled
	}
	if req.HideFromRankings != nil {
		settings.HideFromRankings = *req.HideFromRankings
	}
	if c.GetInt("role") >= common.RoleAdminUser {
		if req.UpstreamModelUpdateNotifyEnabled != nil {
			settings.UpstreamModelUpdateNotifyEnabled = *req.UpstreamModelUpdateNotifyEnabled
		}
		if req.ChannelNotifyEnabled != nil {
			settings.ChannelNotifyEnabled = req.ChannelNotifyEnabled
		}
	}

	// 如果是webhook类型,添加webhook相关设置
	if req.QuotaWarningType == hostdto.NotifyTypeWebhook {
		settings.WebhookUrl = req.WebhookUrl
		if req.WebhookSecret != "" {
			settings.WebhookSecret = req.WebhookSecret
		}
	}

	// 如果提供了通知邮箱，添加到设置中
	if req.QuotaWarningType == hostdto.NotifyTypeEmail && req.NotificationEmail != "" {
		settings.NotificationEmail = req.NotificationEmail
	}

	// 如果是Bark类型，添加Bark URL到设置中
	if req.QuotaWarningType == hostdto.NotifyTypeBark {
		settings.BarkUrl = req.BarkUrl
	}

	// 如果是Gotify类型，添加Gotify配置到设置中
	if req.QuotaWarningType == hostdto.NotifyTypeGotify {
		settings.GotifyUrl = req.GotifyUrl
		settings.GotifyToken = req.GotifyToken
		// Gotify优先级范围0-10，超出范围则使用默认值5
		if req.GotifyPriority < 0 || req.GotifyPriority > 10 {
			settings.GotifyPriority = 5
		} else {
			settings.GotifyPriority = req.GotifyPriority
		}
	}

	// 更新用户设置
	if err := model.UpdateUserSetting(user.Id, settings); err != nil {
		common.ApiErrorT(c, "Update failed")
		return
	}
	if req.HideFromRankings != nil {
		service.InvalidateRankingsCache()
	}

	common.ApiSuccessT(c, "Settings updated", nil)
}

// UpdateUserRadarAutoEffort replaces the caller's radar auto-effort preference.
// It is separate from UpdateUserSetting because the payload is a nested object
// rather than one of that endpoint's flat fields.
func UpdateUserRadarAutoEffort(c *gin.Context) {
	var request hostdto.RadarAutoEffortSetting
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	normalized, err := hostdto.NormalizeRadarAutoEffortSetting(request)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}

	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	setting := user.GetSetting()
	setting.RadarAutoEffort = normalized
	if err := model.UpdateUserSetting(user.Id, setting); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}

	common.ApiSuccessI18n(c, i18n.MsgSettingSaved, nil)
}
