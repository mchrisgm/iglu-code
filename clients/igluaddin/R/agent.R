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

# Calls the agent's socket with a JSON body; TRUE when it answered 204.
post_agent <- function(path, body, socket = Sys.getenv("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock")) {
  out <- suppressWarnings(system2("curl",
    c("-sS", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "5", "--unix-socket", shQuote(socket),
      "-H", shQuote("Content-Type: application/json"), "--data", shQuote(jsonlite::toJSON(body, auto_unbox = TRUE)),
      shQuote(paste0("http://iglu", path))),
    stdout = TRUE, stderr = FALSE))
  identical(out, "204")
}

#' Tick a step of the RStudio tutorials in ~/tutorials, so Iglu's learning
#' centre shows it too (spec 29.3).
tutorial_done <- function(step, socket = Sys.getenv("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock")) {
  if (!grepl("^[a-z0-9]+(-[a-z0-9]+)*$", step)) stop("A step is lower-case words joined by hyphens.")
  ok <- post_agent("/v1/tutorial-event", list(walkthrough = "rstudio-start", step = step), socket)
  message(if (ok) "Done: Iglu's learning centre shows this step." else "Iglu could not be told this time; knit again later.")
  invisible(ok)
}

#' A DBI connection to an attached SQL data source, signed in for you through
#' the iglu-data helper and the source's ODBC data source (spec 8.6).
data_connect <- function(source) {
  if (!grepl("^[a-z0-9]+(-[a-z0-9]+)*$", source)) stop("That is not a data source's name; see ~/data/README.md.")
  name <- toupper(gsub("-", "_", source))
  cred <- jsonlite::fromJSON(paste(system2("iglu-data", c("get", source), stdout = TRUE), collapse = "\n"))
  dsn <- Sys.getenv(paste0("IGLU_DATA_", name, "_DSN"), paste0("IGLU_", name))
  # shortcut: needs the DBI and odbc R packages in the template; others connect with their own driver and these values.
  DBI::dbConnect(odbc::odbc(), dsn = dsn,
                 uid = cred[[paste0("IGLU_DATA_", name, "_USER")]], pwd = cred[[paste0("IGLU_DATA_", name, "_PASSWORD")]])
}
