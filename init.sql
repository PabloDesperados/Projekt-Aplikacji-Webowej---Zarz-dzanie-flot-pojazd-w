CREATE TABLE IF NOT EXISTS users (
    id SERIAL PRIMARY KEY,
    username VARCHAR(50) UNIQUE NOT NULL,
    password VARCHAR(100) NOT NULL
);

CREATE TABLE IF NOT EXISTS vehicles (
    id SERIAL PRIMARY KEY,
    plate_number VARCHAR(20) UNIQUE NOT NULL,
    model VARCHAR(100) NOT NULL
);

-- testowy użytkownik (login: admin, hasło: admin123)
INSERT INTO users (username, password) 
VALUES ('admin', 'admin123') 
ON CONFLICT (username) DO NOTHING;