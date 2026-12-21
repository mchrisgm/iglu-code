# Query a data source with iglu-data

The data sources attached to this igloo are in the **Data** panel of the Iglu view. Iglu
hands out credentials for them as you connect, so there is no password to copy.

1. Open a Python, R or SQL file.
2. Run **Iglu: Insert data snippet** and pick a source.
3. Run the snippet. In Python it uses `iglu_data`:

```python
import iglu_data
conn = iglu_data.connect("demo-market-data")
```

What you may read or write comes from your groups in Iglu. Every connection is audited.
