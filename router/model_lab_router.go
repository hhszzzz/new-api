package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerModelLabRoutes(apiRouter *gin.RouterGroup) {
	modelLabRoute := apiRouter.Group("/model-lab")
	modelLabRoute.Use(middleware.UserAuth(), middleware.DisableCache())
	{
		modelLabRoute.GET("/board", controller.GetModelLabBoard)
		modelLabRoute.GET("/board/runs", controller.GetModelLabBoardRuns)
		modelLabRoute.GET("/board/runs/:runId", controller.GetModelLabBoardRunDetail)
		modelLabRoute.GET("/cases", controller.GetModelLabCases)

		modelLabRoute.POST("/self-test/degradation", middleware.SiteClosureAPI(), controller.RunDegradationSelfTest)
		modelLabRoute.POST("/self-test/fingerprint", middleware.SiteClosureAPI(), controller.RunFingerprintSelfTest)
		modelLabRoute.GET("/self-test/history", controller.GetModelLabSelfTestHistory)
		modelLabRoute.GET("/self-test/history/:runId", controller.GetModelLabSelfTestHistoryDetail)
		modelLabRoute.DELETE("/self-test/history/:runId", controller.DeleteModelLabSelfTestHistory)
	}

	adminRoute := apiRouter.Group("/model-lab/admin")
	adminRoute.Use(middleware.RootAuth(), middleware.DisableCache())
	{
		adminRoute.GET("/settings", controller.GetModelLabAdminSettings)
		adminRoute.PUT("/settings", controller.UpdateModelLabAdminSettings)

		adminRoute.GET("/cases", controller.ListModelLabAdminCases)
		adminRoute.POST("/cases", controller.CreateModelLabAdminCase)
		adminRoute.PUT("/cases/:id", controller.UpdateModelLabAdminCase)
		adminRoute.DELETE("/cases/:id", controller.DeleteModelLabAdminCase)
		adminRoute.POST("/cases/preview-grade", controller.PreviewGradeModelLabCase)

		adminRoute.POST("/inspect", controller.TriggerModelLabInspect)
		adminRoute.GET("/runs", controller.ListModelLabAdminRuns)
		adminRoute.GET("/runs/:runId", controller.GetModelLabAdminRunDetail)

		adminRoute.GET("/lmfp/status", controller.GetModelLabLMFPStatus)
		adminRoute.POST("/lmfp/refresh", controller.RefreshModelLabLMFPBank)
	}
}
