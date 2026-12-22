# {{project}}: analyst sample

This walkthrough takes about 15 minutes. You load a CSV, chart it in a
notebook and host the chart as `my-first-app`.

## 1. Set up

Open a terminal in this folder and run:

```sh
uv sync
```

## 2. Load the data and chart it

1. Look at `data/sales.csv`. It is made-up data, so it is safe to keep here.
2. Open `notebooks/chart.ipynb`.
3. Choose the `.venv` Python when asked, then run each cell with Shift+Enter.

Try changing `kind="bar"` to `kind="line"` and run the cell again.

## 3. Host it

`app.py` shows the same chart as a web page. Try it:

```sh
uv run streamlit run app.py --server.port 8501
```

Then, in Iglu, open this igloo's page, choose the Hosting tab and add a site
named `my-first-app` on port 8501, private to you. If your policies do not
allow hosting, the tab says so and you can stop here.

## 4. Save your work

Commit and push, then choose Finish on the Dashboard.

Started by {{owner_name}} in {{year}} from an Iglu sample.
