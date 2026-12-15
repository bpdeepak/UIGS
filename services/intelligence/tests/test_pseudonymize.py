"""What the model sees instead of real values."""

from __future__ import annotations

from app.pseudonymize import Pseudonymizer, label_for


def test_labels_follow_the_attribute_family():
    assert label_for("emailAddress") == "EMAIL"
    assert label_for("givenName") == "NAME"
    assert label_for("address.street") == "ADDRESS"
    assert label_for("degree") == "VALUE"


def test_the_same_value_keeps_one_placeholder():
    hidden = Pseudonymizer()
    first = hidden.hide("email", "a@example.com")
    second = hidden.hide("emailAddress", "a@example.com")
    assert first == second == "<EMAIL_1>"
    assert hidden.hide("email", "b@example.com") == "<EMAIL_2>"


def test_restore_puts_the_values_back():
    hidden = Pseudonymizer()
    hidden.hide_attributes({"email": "a@example.com", "name": "B P Deepak"})
    assert hidden.restore("<EMAIL_1> belongs to <NAME_1>") == "a@example.com belongs to B P Deepak"


def test_blank_values_are_left_alone():
    assert Pseudonymizer().hide("email", "   ") == "   "
