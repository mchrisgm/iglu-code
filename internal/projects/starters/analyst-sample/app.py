import pandas as pd
import streamlit as st

sales = pd.read_csv("data/sales.csv")

st.title("My first app")
st.bar_chart(sales.pivot(index="month", columns="region", values="sales"))
