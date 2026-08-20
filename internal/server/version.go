package server

// Version identifica o build em /health — bump manual a cada deploy
// relevante. Existe porque o EasyPanel não expõe o commit rodando e já
// perdemos horas sem saber se o binário no ar era o novo ou o velho.
const Version = "2026-08-20.6-resync-diag"
