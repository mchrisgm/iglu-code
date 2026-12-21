#' Insert data snippet: code that reads one of the igloo's data sources.
insert_data_snippet <- function(info = igloo_info(), choose = utils::select.list,
                                insert = function(text) rstudioapi::insertText(text = text)) {
  if (is.null(info)) return(invisible(message("Iglu has not told this igloo about itself yet.")))
  snippets <- r_snippets(info)
  if (length(snippets) == 0) return(invisible(message("No data sources with an R snippet are attached to this igloo.")))
  name <- if (length(snippets) == 1) names(snippets) else choose(names(snippets), title = "Insert a snippet for which data source?")
  if (!nzchar(name)) return(invisible(NULL))
  insert(paste0(snippets[[name]], "\n"))
  invisible(name)
}

#' Finish: open the igloo's Finish dialog in Iglu, where saving happens.
finish <- function(info = igloo_info(), open = utils::browseURL) {
  if (is.null(info)) return(invisible(message("Iglu has not told this igloo about itself yet.")))
  open(info$links$finish)
  invisible(info$links$finish)
}
