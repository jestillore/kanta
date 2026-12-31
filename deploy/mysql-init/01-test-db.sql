-- Store tests create a throwaway database per test, named kanta_test_*,
-- so they never touch dev data and can run in parallel.
GRANT ALL PRIVILEGES ON `kanta\_test%`.* TO 'kanta'@'%';
