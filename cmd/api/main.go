package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/golang-jwt/jwt/v5"
	_ "github.com/lib/pq"
)

// Klucz szyfrujący tokeny JWT
var jwtKey = []byte("super_tajny_klucz_floty")

type Vehicle struct {
	ID          int    `json:"id"`
	PlateNumber string `json:"plate_number"`
	Model       string `json:"model"`
}

type LoginCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type Claims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Struktura do wyciągania statystyk w celach demonstracyjnych
type ApiLog struct {
	ID         int       `json:"id"`
	Username   string    `json:"username"`
	Endpoint   string    `json:"endpoint"`
	Method     string    `json:"method"`
	IPAddress  string    `json:"ip_address"`
	AccessedAt time.Time `json:"accessed_at"`
}

var db *sql.DB

type contextKey string

const usernameKey contextKey = "username"

func main() {
	var err error
	connStr := "postgres://postgres:supersecretpassword@localhost:5432/fleet_pulse?sslmode=disable"
	db, err = sql.Open("postgres", connStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	initScript, err := os.ReadFile("init.sql")
	if err != nil {
		log.Fatal("Nie można odczytać pliku init.sql: ", err)
	}
	_, err = db.Exec(string(initScript))
	if err != nil {
		log.Fatal("Błąd uruchamiania skryptu init.sql: ", err)
	}

	r := chi.NewRouter()
	r.Use(middleware.Logger)

	// Endpointy publiczne
	r.Post("/api/login", loginHandler)

	// frontend
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "index.html")
	})

	// Zabezpieczona strefa API z pełnym systemem logowania statystyk (Poziom III)
	r.Route("/api", func(r chi.Router) {
		r.Use(jwtMiddleware)        // 1. Sprawdź czy użytkownik ma uprawnienia
		r.Use(statisticsMiddleware) // 2. Zaloguj jego aktywność w bazie danych (Poziom III)

		r.Get("/vehicles", getVehicles)
		r.Post("/vehicles", createVehicle)
		r.Put("/vehicles/{id}", updateVehicle)
		r.Delete("/vehicles/{id}", deleteVehicle)

		// Ekstra endpoint do pokazania doktorowi zgromadzonych statystyk!
		r.Get("/stats", getStatsHandler)
	})

	fmt.Println("Serwer FleetPulse (Poziom III - JWT + Stats) działa na porcie :8080...")
	log.Fatal(http.ListenAndServe(":8080", r))
}

// --- MIDDLEWARE JWT ---
func jwtMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			http.Error(w, "Brak nagłówka Authorization", http.StatusUnauthorized)
			return
		}

		parts := strings.Split(authHeader, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			http.Error(w, "Niepoprawny format nagłówka Authorization", http.StatusUnauthorized)
			return
		}

		tokenStr := parts[1]
		claims := &Claims{}

		token, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
			return jwtKey, nil
		})

		if err != nil || !token.Valid {
			http.Error(w, "Nieautoryzowany: Niepoprawny token JWT", http.StatusUnauthorized)
			return
		}

		// Przekazujemy username do kontekstu żądania, żeby pobrało go middleware statystyk
		ctx := context.WithValue(r.Context(), usernameKey, claims.Username)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// --- POZIOM III: MIDDLEWARE STATYSTYK I LOGÓW INTERFEJSU API ---
func statisticsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Wyciągamy użytkownika z kontekstu (ustawionego wcześniej przez JWT)
		username, ok := r.Context().Value(usernameKey).(string)
		if !ok {
			username = "unknown"
		}

		endpoint := r.URL.Path
		method := r.Method
		ipAddress := r.RemoteAddr

		// Zapis statystyk bezpośrednio do bazy danych PostgreSQL
		_, err := db.Exec(
			"INSERT INTO api_logs (username, endpoint, method, ip_address) VALUES ($1, $2, $3, $4)",
			username, endpoint, method, ipAddress,
		)
		if err != nil {
			log.Println("Błąd podczas zapisywania statystyk API do bazy: ", err)
		}

		next.ServeHTTP(w, r)
	})
}

// --- OBSŁUGA LOGOWANIA ---
func loginHandler(w http.ResponseWriter, r *http.Request) {
	var creds LoginCredentials
	if err := json.NewDecoder(r.Body).Decode(&creds); err != nil {
		http.Error(w, "Zły format danych", http.StatusBadRequest)
		return
	}

	var dbPassword string
	err := db.QueryRow("SELECT password FROM users WHERE username = $1", creds.Username).Scan(&dbPassword)
	if err != nil || dbPassword != creds.Password {
		http.Error(w, "Niepoprawny login lub hasło", http.StatusUnauthorized)
		return
	}

	expirationTime := time.Now().Add(15 * time.Minute)
	claims := &Claims{
		Username: creds.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expirationTime),
		},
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

// --- ENDPOINT DO POKAZANIA STATYSTYK (POZIOM III) ---
func getStatsHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id, username, endpoint, method, ip_address, accessed_at FROM api_logs ORDER BY accessed_at DESC")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	logs := []ApiLog{}
	for rows.Next() {
		var l ApiLog
		if err := rows.Scan(&l.ID, &l.Username, &l.Endpoint, &l.Method, &l.IPAddress, &l.AccessedAt); err == nil {
			logs = append(logs, l)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs)
}

// --- CRUD POJAZDÓW ---
func getVehicles(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id, plate_number, model FROM vehicles")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	list := []Vehicle{}
	for rows.Next() {
		var v Vehicle
		if err := rows.Scan(&v.ID, &v.PlateNumber, &v.Model); err == nil {
			list = append(list, v)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(list)
}

func createVehicle(w http.ResponseWriter, r *http.Request) {
	var v Vehicle
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err := db.QueryRow("INSERT INTO vehicles(plate_number, model) VALUES($1, $2) RETURNING id", v.PlateNumber, v.Model).Scan(&v.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(v)
}

func updateVehicle(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, _ := strconv.Atoi(idStr)

	var v Vehicle
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	_, err := db.Exec("UPDATE vehicles SET plate_number=$1, model=$2 WHERE id=$3", v.PlateNumber, v.Model, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Write([]byte(`{"message": "Zaktualizowano pomyslnie"}`))
}

func deleteVehicle(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, _ := strconv.Atoi(idStr)

	_, err := db.Exec("DELETE FROM vehicles WHERE id=$1", id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Write([]byte(`{"message": "Usunieto pomyslnie"}`))
}
