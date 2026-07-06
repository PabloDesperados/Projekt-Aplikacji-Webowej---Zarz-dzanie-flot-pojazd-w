package main

import (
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

var db *sql.DB

func main() {
	var err error
	connStr := "postgres://postgres:supersecretpassword@localhost:5432/fleet_pulse?sslmode=disable"
	db, err = sql.Open("postgres", connStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// KROK Z POZIOMU II: Wczytanie skryptu inicjalizującego z pliku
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

	// Endpointy prywatne - ZABEZPIECZONE PRZEZ JWT (Poziom II)
	r.Route("/api/vehicles", func(r chi.Router) {
		r.Use(jwtMiddleware) // Każde żądanie poniżej musi mieć poprawny token!

		r.Get("/", getVehicles)
		r.Post("/", createVehicle)
		r.Put("/{id}", updateVehicle)
		r.Delete("/{id}", deleteVehicle)
	})

	fmt.Println("Serwer FleetPulse (Poziom II - JWT) działa na porcie :8080...")
	log.Fatal(http.ListenAndServe(":8080", r))
}

// --- MIDDLEWARE JWT (Autoryzacja Poziomu II) ---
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
			http.Error(w, "Nieautoryzowany: Niepoprawny lub wygasły token token JWT", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// --- OBSŁUGA LOGOWANIA (Generowanie JWT) ---
func loginHandler(w http.ResponseWriter, r *http.Request) {
	var creds LoginCredentials
	if err := json.NewDecoder(r.Body).Decode(&creds); err != nil {
		http.Error(w, "Zły format danych wejściowych", http.StatusBadRequest)
		return
	}

	// Weryfikacja użytkownika z bazą danych
	var dbPassword string
	err := db.QueryRow("SELECT password FROM users WHERE username = $1", creds.Username).Scan(&dbPassword)
	if err != nil || dbPassword != creds.Password {
		http.Error(w, "Niepoprawny login lub hasło", http.StatusUnauthorized)
		return
	}

	// Tworzenie tokenu ważnego przez 15 minut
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

// --- TRADYCYJNY CRUD (Pojazdy) ---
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
