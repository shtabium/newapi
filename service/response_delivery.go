package service

import (
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
)

// Embedded writer retains Gin's flushing, hijacking and close notification
// interfaces, while errors from every HTTP adapter reach common billing.
type deliveryResponseWriter struct {
	gin.ResponseWriter
	context *gin.Context
}

func (w *deliveryResponseWriter) Write(data []byte) (int, error) {
	count, err := w.ResponseWriter.Write(data)
	if err != nil || count != len(data) {
		w.context.Set("response_body_write_failed", true)
		if err == nil {
			err = io.ErrShortWrite
		}
	}
	return count, err
}
func (w *deliveryResponseWriter) WriteString(data string) (int, error) {
	count, err := w.ResponseWriter.WriteString(data)
	if err != nil || count != len(data) {
		w.context.Set("response_body_write_failed", true)
		if err == nil {
			err = io.ErrShortWrite
		}
	}
	return count, err
}
func TrackResponseDelivery(c *gin.Context) {
	if _, ok := c.Writer.(*deliveryResponseWriter); ok {
		return
	}
	c.Writer = &deliveryResponseWriter{ResponseWriter: c.Writer, context: c}
}

// Preserve ResponseController access to deadlines through the wrapper.
func (w *deliveryResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
