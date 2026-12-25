{
  pkgs,
  ...
}:
{
  packages = with pkgs; [
    go
    gofumpt
    golines
  ];

  # Made-up messages, no login: `go run .` then http://127.0.0.1:8080
  env.ANNOUNCE_DEMO = "true";
}
