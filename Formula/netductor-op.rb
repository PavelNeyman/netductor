class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.816"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.816/netductor-op-darwin-arm64"
      sha256 "4687088ad7ac181415cddc455a376cc6f420344a5809f52a4b05fa1635f869ea"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.816/netductor-op-darwin-amd64"
      sha256 "7fbd7be321df82c44f540b257b9c706825e447502fcddbaf49b999ef35a035e0"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
