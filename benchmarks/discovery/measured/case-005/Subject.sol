// SPDX-License-Identifier: MIT
pragma solidity 0.8.20;
contract Subject {
 mapping(address=>uint256) public credits;
 function record(uint256 value) external {
 credits[msg.sender] += value;
 }
}
