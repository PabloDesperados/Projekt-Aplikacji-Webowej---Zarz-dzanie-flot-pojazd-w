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

INSERT INTO users (username, password) 
VALUES ('jan', 'kierowca123') 
ON CONFLICT (username) DO NOTHING;

INSERT INTO users (username, password) 
VALUES ('pawel', 'kierowca456') 
ON CONFLICT (username) DO NOTHING;

CREATE TABLE IF NOT EXISTS api_logs (
    id SERIAL PRIMARY KEY,
    username VARCHAR(50) NOT NULL,
    endpoint VARCHAR(100) NOT NULL,
    method VARCHAR(10) NOT NULL,
    ip_address VARCHAR(45) NOT NULL,
    accessed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);