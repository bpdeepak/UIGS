"""UIGS intelligence service: link scoring and the identity assistant.

Called only by graph-engine, over HTTPS, with HMAC-signed requests. It holds no
database credentials and no user state: the graph context it needs arrives with
each request.
"""
