package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	_ "github.com/lib/pq"
)

// Klucz szyfrujący tokeny JWT
var jwtKey = []byte("super_tajny_klucz_pulse")
var db *sql.DB

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type User struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type Vehicle struct {
	ID          int    `json:"id"`
	PlateNumber string `json:"plate_number"`
	Model       string `json:"model"`
}

type ApiLog struct {
	ID         int       `json:"id"`
	Username   string    `json:"username"`
	Endpoint   string    `json:"endpoint"`
	Method     string    `json:"method"`
	IPAddress  string    `json:"ip_address"`
	AccessedAt time.Time `json:"accessed_at"`
}

func main() {
	var err error
	connStr := "host=localhost port=5432 user=postgres password=supersecretpassword dbname=fleet_pulse sslmode=disable"

	for i := 0; i < 5; i++ {
		db, err = sql.Open("postgres", connStr)
		if err == nil {
			err = db.Ping()
			if err == nil {
				break
			}
		}
		log.Println("Oczekiwanie na bazę danych PostgreSQL...")
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatal("Nie można połączyć się z bazą danych:", err)
	}
	defer db.Close()

	// Routing
	http.HandleFunc("/", serveFrontend)
	http.HandleFunc("/api/login", loginHandler)
	http.HandleFunc("/api/vehicles", authMiddleware(vehiclesHandler))
	http.HandleFunc("/api/stats", authMiddleware(statsHandler))
	http.HandleFunc("/api/stats/grpc", authMiddleware(grpcMockHandler)) // gRPC Mock
	http.HandleFunc("/api/ws", wsHandler)                               // WebSockets Live

	log.Println("🚀 Serwer FleetPulse uruchomiony na http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func serveFrontend(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "index.html")
}

// WEBSOCKETS: Wysyłanie pakietów telemetrycznych GPS live co sekundę
func wsHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("Błąd upgrade do WebSocket:", err)
		return
	}
	defer conn.Close()

	statuses := []string{"W TRASIE", "ROZŁADUNEK", "PAUZA"}

	// Mapa przechowująca stałe przesunięcia dla pojazdów, aby nie skakały po całej mapie świata
	offsets := make(map[string][2]float64)

	for {
		rows, err := db.Query("SELECT plate_number, model FROM vehicles")
		if err != nil {
			_ = conn.WriteJSON(map[string]interface{}{"error": "BŁĄD BAZY DANYCH"})
			time.Sleep(2 * time.Second)
			continue
		}

		type VehicleLive struct {
			Plate  string  `json:"plate"`
			Model  string  `json:"model"`
			Lat    float64 `json:"lat"`
			Lng    float64 `json:"lng"`
			Status string  `json:"status"`
		}

		var activeVehicles []VehicleLive

		for rows.Next() {
			var plate, model string
			if err := rows.Scan(&plate, &model); err == nil {
				// Jeśli pojazd pojawia się pierwszy raz, generowane jest dla niego unikalne przesunięcie startowe
				if _, exists := offsets[plate]; !exists {
					offsets[plate] = [2]float64{
						(rand.Float64() - 0.5) * 0.04,
						(rand.Float64() - 0.5) * 0.04,
					}
				}

				// Bazowa pozycja Warszawy + unikalny offset pojazdu + mikro-drgania ruchu
				baseOffset := offsets[plate]
				lat := 52.2297 + baseOffset[0] + (rand.Float64()-0.5)*0.002
				lng := 21.0122 + baseOffset[1] + (rand.Float64()-0.5)*0.002
				status := statuses[rand.Intn(len(statuses))]

				activeVehicles = append(activeVehicles, VehicleLive{
					Plate:  plate,
					Model:  model,
					Lat:    lat,
					Lng:    lng,
					Status: status,
				})
			}
		}
		rows.Close()

		// Cała tablica pojazdów
		if err := conn.WriteJSON(activeVehicles); err != nil {
			break
		}
		time.Sleep(1 * time.Second)
	}
}

// gRPC MOCK: zapytania do mikroserwisu analitycznego
func grpcMockHandler(w http.ResponseWriter, r *http.Request, username string) {
	w.Header().Set("Content-Type", "application/json")
	// Symulacja skomplikowanych obliczeń z mikroserwisu gRPC
	report := map[string]interface{}{
		"avg_fuel":         31.4,
		"efficiency_score": 94,
		"source":           "Analytics Service (via gRPC)",
	}
	json.NewEncoder(w).Encode(report)
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Metoda niedozwolona", http.StatusMethodNotAllowed)
		return
	}
	var creds User
	if err := json.NewDecoder(r.Body).Decode(&creds); err != nil {
		http.Error(w, "Zły format danych", http.StatusBadRequest)
		return
	}

	var storedPassword string
	err := db.QueryRow("SELECT password FROM users WHERE username = $1", creds.Username).Scan(&storedPassword)
	if err != nil || storedPassword != creds.Password {
		http.Error(w, "Nieprawidłowy login lub hasło", http.StatusUnauthorized)
		return
	}

	expirationTime := time.Now().Add(24 * time.Hour)
	claims := &jwt.RegisteredClaims{
		Subject:   creds.Username,
		ExpiresAt: jwt.NewNumericDate(expirationTime),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(jwtKey)
	if err != nil {
		http.Error(w, "Błąd generowania tokenu", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"token": tokenString})
}

func authMiddleware(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			http.Error(w, "Brak autoryzacji", http.StatusUnauthorized)
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		claims := &jwt.RegisteredClaims{}

		token, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
			return jwtKey, nil
		})

		if err != nil || !token.Valid {
			http.Error(w, "Niepoprawny token", http.StatusUnauthorized)
			return
		}

		// ZAPIS LOGU W CZASIE RZECZYWISTYM DO BAZY
		_, _ = db.Exec(
			"INSERT INTO api_logs (username, endpoint, method, ip_address) VALUES ($1, $2, $3, $4)",
			claims.Subject, r.URL.Path, r.Method, r.RemoteAddr,
		)

		next(w, r, claims.Subject)
	}
}

func vehiclesHandler(w http.ResponseWriter, r *http.Request, username string) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		// Pobieramy parametry limit i offset z adresu URL (z domyślnymi wartościami)
		limit := r.URL.Query().Get("limit")
		offset := r.URL.Query().Get("offset")

		if limit == "" {
			limit = "5" // Domyślnie pokazujemy 5 pojazdów
		}
		if offset == "" {
			offset = "0"
		}

		// Bezpieczne zapytanie SQL z dynamicznym limitem i przesunięciem
		query := fmt.Sprintf("SELECT id, plate_number, model FROM vehicles ORDER BY id DESC LIMIT %s OFFSET %s", limit, offset)
		rows, err := db.Query(query)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		var list []Vehicle
		for rows.Next() {
			var v Vehicle
			if err := rows.Scan(&v.ID, &v.PlateNumber, &v.Model); err == nil {
				list = append(list, v)
			}
		}
		json.NewEncoder(w).Encode(list)

	} else if r.Method == http.MethodPost {
		var v Vehicle
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		err := db.QueryRow(
			"INSERT INTO vehicles (plate_number, model) VALUES ($1, $2) RETURNING id",
			v.PlateNumber, v.Model,
		).Scan(&v.ID)

		if err != nil {
			http.Error(w, "Błąd zapisu (np. duplikacja rejestracji)", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(v)
	}
}

func statsHandler(w http.ResponseWriter, r *http.Request, username string) {
	w.Header().Set("Content-Type", "application/json")
	rows, err := db.Query("SELECT id, username, endpoint, method, ip_address, accessed_at FROM api_logs ORDER BY id DESC LIMIT 50")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var logs []ApiLog
	for rows.Next() {
		var l ApiLog
		if err := rows.Scan(&l.ID, &l.Username, &l.Endpoint, &l.Method, &l.IPAddress, &l.AccessedAt); err == nil {
			logs = append(logs, l)
		}
	}
	json.NewEncoder(w).Encode(logs)
}
