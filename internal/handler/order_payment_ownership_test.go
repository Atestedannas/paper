package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/paper-format-checker/backend/internal/model"
	"github.com/paper-format-checker/backend/internal/service"
)

type ownedOrderTestService struct {
	service.OrderService
	order       *model.Order
	cancelCalls int
}

func (s *ownedOrderTestService) GetOrderByID(id uuid.UUID) (*model.Order, error) {
	return s.order, nil
}

func (s *ownedOrderTestService) CancelOrder(id uuid.UUID) error {
	s.cancelCalls++
	return nil
}

type ownedPaymentTestService struct {
	service.PaymentService
	calls int
}

func (s *ownedPaymentTestService) CreatePayment(orderID uuid.UUID, method, paymentType, clientIP string) (*model.PaymentRecord, map[string]interface{}, error) {
	s.calls++
	return &model.PaymentRecord{}, map[string]interface{}{}, nil
}

func TestOrderAndPaymentRequireOwner(t *testing.T) {
	owner := uuid.New()
	orderID := uuid.New()
	for _, tc := range []struct {
		name   string
		userID uuid.UUID
		want   int
	}{
		{"owner", owner, http.StatusOK},
		{"other account", uuid.New(), http.StatusNotFound},
		{"unauthenticated", uuid.Nil, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orders := &ownedOrderTestService{order: &model.Order{ID: orderID, UserID: owner, OrderNo: "private-owner-order"}}
			payments := &ownedPaymentTestService{}
			orderHandler := &OrderHandler{orderService: orders}
			paymentHandler := &PaymentHandler{paymentService: payments, orderService: orders}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				if tc.userID != uuid.Nil {
					c.Set("user_id", tc.userID)
				}
			})
			router.GET("/orders/:id", orderHandler.GetOrderByID)
			router.POST("/payment", paymentHandler.CreatePayment)
			router.PUT("/orders/:id/cancel", orderHandler.CancelOrder)
			server := httptest.NewServer(router)
			t.Cleanup(server.Close)

			response, err := server.Client().Get(server.URL + "/orders/" + orderID.String())
			if err != nil {
				t.Fatalf("GET order as %s: %v", tc.userID, err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatalf("read GET order as %s: %v", tc.userID, err)
			}
			if response.StatusCode != tc.want {
				t.Errorf("GET order as %s status = %d, want %d", tc.userID, response.StatusCode, tc.want)
			}
			if tc.userID != owner && strings.Contains(string(body), "private-owner-order") {
				t.Errorf("GET order as %s leaked owner order, want no order details", tc.userID)
			}

			response, err = server.Client().Post(server.URL+"/payment", "application/json",
				strings.NewReader(`{"order_id":"`+orderID.String()+`","payment_method":"alipay"}`))
			if err != nil {
				t.Fatalf("POST payment as %s: %v", tc.userID, err)
			}
			response.Body.Close()
			want := tc.want
			wantCalls := 0
			if tc.userID == owner {
				want = http.StatusCreated
				wantCalls = 1
			}
			if response.StatusCode != want {
				t.Errorf("POST payment as %s status = %d, want %d", tc.userID, response.StatusCode, want)
			}
			if payments.calls != wantCalls {
				t.Errorf("POST payment as %s provider calls = %d, want %d", tc.userID, payments.calls, wantCalls)
			}
			request, err := http.NewRequest(http.MethodPut, server.URL+"/orders/"+orderID.String()+"/cancel", nil)
			if err != nil {
				t.Fatalf("create cancel request as %s: %v", tc.userID, err)
			}
			response, err = server.Client().Do(request)
			if err != nil {
				t.Fatalf("PUT cancel as %s: %v", tc.userID, err)
			}
			response.Body.Close()
			if response.StatusCode != tc.want {
				t.Errorf("PUT cancel as %s status = %d, want %d", tc.userID, response.StatusCode, tc.want)
			}
			if orders.cancelCalls != wantCalls {
				t.Errorf("PUT cancel as %s mutation calls = %d, want %d", tc.userID, orders.cancelCalls, wantCalls)
			}
		})
	}
}
