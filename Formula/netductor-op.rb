class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.801"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.801/netductor-op-darwin-arm64"
      sha256 "5860e0dc5e95d5d736ca768dc23033ceadfdb5a8a16a54cd710ecb7888b89528"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.801/netductor-op-darwin-amd64"
      sha256 "ef37d1003cd72b1cfd13621e7f811641427375d386df0abbafb2696f61efb835"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
