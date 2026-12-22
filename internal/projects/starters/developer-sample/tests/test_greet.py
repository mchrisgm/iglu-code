from fastapi.testclient import TestClient

from app.main import app

client = TestClient(app)


def test_greet():
    assert client.get("/greet/Sam").json() == {"message": "Hello, Sam"}


def test_unknown_language():
    assert client.get("/greet/Sam?lang=xx").status_code == 404
