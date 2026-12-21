# Rscript clients/igluaddin/check/run.R: the addins against a fake agent socket.
here <- dirname(sub("^--file=", "", grep("^--file=", commandArgs(FALSE), value = TRUE)))
for (f in list.files(file.path(here, "..", "R"), full.names = TRUE)) source(f)

dir <- tempfile("iglu"); dir.create(dir)
sock <- file.path(dir, "agent.sock")
system2("python3", c(file.path(here, "..", "..", "jupyterlab-iglu", "tests", "fake_agent.py"), sock), wait = FALSE)
for (i in 1:50) if (file.exists(sock)) break else Sys.sleep(0.1)

stopifnot(is.null(igloo_info(file.path(dir, "missing.sock"))))
info <- igloo_info(sock)
stopifnot(info$name == "risk-model")

inserted <- NULL
picked <- insert_data_snippet(info, insert = function(text) inserted <<- text)
stopifnot(picked == "demo-market-data", grepl("IGLU_DATA_DEMO_MARKET_DATA_DSN", inserted), endsWith(inserted, "\n"))

# Several sources: the user picks one; cancelling inserts nothing.
info$sources[[2]] <- list(name = "trades", snippets = list(r = "trades <- 1"))
stopifnot(insert_data_snippet(info, choose = function(x, title) "trades", insert = function(text) inserted <<- text) == "trades")
stopifnot(inserted == "trades <- 1\n")
inserted <- NULL
insert_data_snippet(info, choose = function(x, title) "", insert = function(text) inserted <<- text)
stopifnot(is.null(inserted))

opened <- NULL
finish(info, open = function(url) opened <<- url)
stopifnot(opened == "https://iglu.example/igloos/ig-1?action=finish&source=editor")

stopifnot(is.null(suppressMessages(finish(NULL, open = stop))))

stopifnot(isTRUE(suppressMessages(tutorial_done("charting", sock))))
stopifnot(isFALSE(suppressMessages(tutorial_done("nope", sock))))
stopifnot(inherits(try(tutorial_done("../x", sock), silent = TRUE), "try-error"))
system2("pkill", c("-f", shQuote(sock)))
cat("igluaddin: all checks passed\n")
