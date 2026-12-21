#' What the igloo's agent knows about this igloo (spec 12.20).
#'
#' Reads the agent's local socket with the curl command, because base R
#' cannot open a Unix socket. Returns NULL until Iglu has told the agent.
igloo_info <- function(socket = Sys.getenv("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock")) {
  out <- suppressWarnings(system2("curl",
    c("-fsS", "--max-time", "5", "--unix-socket", shQuote(socket), "http://iglu/v1/igloo"),
    stdout = TRUE, stderr = FALSE))
  if (!is.null(attr(out, "status")) || length(out) == 0) return(NULL)
  jsonlite::fromJSON(paste(out, collapse = "\n"), simplifyVector = FALSE)
}

# The R snippets of the attached sources, named by source.
r_snippets <- function(info) {
  snippets <- list()
  for (s in info$sources) {
    if (!is.null(s$snippets$r)) snippets[[s$name]] <- s$snippets$r
  }
  snippets
}
