package controller

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func ShtabiumCatalog(c *gin.Context) {
	access, token, user, err := model.GetShtabiumAccess(c.Param("id"), c.Query("customerId"))
	if err != nil {
		shtabiumError(c, err)
		return
	}
	catalog, err := service.ExportShtabiumCatalog(access, token, user)
	if err != nil {
		shtabiumError(c, err)
		return
	}
	c.JSON(http.StatusOK, catalog)
}
