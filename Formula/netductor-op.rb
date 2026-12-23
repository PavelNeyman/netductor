class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.817"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.817/netductor-op-darwin-arm64"
      sha256 "88c9037e14437569a294eec1648a06a3efb30b63f3a55ffe4cd6cdb36b43bbbd"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.817/netductor-op-darwin-amd64"
      sha256 "8fc540e87dcdb4a8524c9ef48b08c9aa8053b3e6722f8c616d84e095c164c539"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
